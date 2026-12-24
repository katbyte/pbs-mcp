package tools

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/pointer"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

var updateSettings = flag.Bool("update", false, "write settings.json from the server's description of its API")

// settingCalls are the calls whose settings the tools describe: each kind's create and update, and those the tools of their own take settings for.
func settingCalls() []string {
	calls := map[string]bool{}
	for _, k := range (&registry{pbs: &pbs.Client{}}).kinds() {
		for _, f := range k.flavours {
			if f.create != "" {
				calls[f.create] = true
			}
			if f.update != "" {
				calls[f.update] = true
			}
		}
	}

	return slices.Sorted(maps.Keys(calls))
}

// settings.json is what the server's own description of its API says each call takes, so the tools' schemas move with the server.
func TestTheSettingsAreTheServersOwn(t *testing.T) {
	t.Parallel()

	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("..").Resolve()
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(svc.Path(svc.Spec))
	if err != nil {
		t.Fatal(err)
	}
	var doc []apiNode
	if err := json.Unmarshal(text, &doc); err != nil {
		t.Fatal(err)
	}

	all := map[string]map[string]setting{}
	for _, call := range settingCalls() {
		method, path, _ := strings.Cut(call, " ")
		node := findNode(doc, path)
		if node == nil || node.Info[method] == nil {
			t.Errorf("the description has no %s", call)

			continue
		}
		all[call] = settingsIn(node.Info[method].Parameters, path)
	}

	want, err := json.MarshalIndent(all, "", "\t")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if pointer.From(updateSettings) {
		if err := os.WriteFile("settings.json", want, 0o600); err != nil {
			t.Fatal(err)
		}

		return
	}
	if !bytes.Equal(want, settingsText) {
		t.Error("settings.json is not what the description says: run go test ./tools/ -run TestTheSettingsAreTheServersOwn -update")
	}
}

// apiNode is a path in the server's description of its API.
type apiNode struct {
	Path     string                `json:"path"`
	Info     map[string]*apiMethod `json:"info"`
	Children []apiNode             `json:"children"`
}

// apiMethod is one call on a path.
type apiMethod struct {
	Parameters apiSchema `json:"parameters"`
}

// apiSchema is a value as the description gives it.
type apiSchema struct {
	Type        string               `json:"type"`
	Description string               `json:"description"`
	Enum        []string             `json:"enum"`
	Default     any                  `json:"default"`
	Minimum     *float64             `json:"minimum"`
	Maximum     *float64             `json:"maximum"`
	Optional    any                  `json:"optional"`
	TypeText    string               `json:"typetext"`
	Format      json.RawMessage      `json:"format"`
	Items       *apiSchema           `json:"items"`
	Properties  map[string]apiSchema `json:"properties"`
	AllOf       []apiSchema          `json:"allOf"`
}

// findNode is the node of a path.
func findNode(nodes []apiNode, path string) *apiNode {
	for i := range nodes {
		if nodes[i].Path == path {
			return &nodes[i]
		}
		if n := findNode(nodes[i].Children, path); n != nil {
			return n
		}
	}

	return nil
}

// properties are a schema's properties, those of each part of an allOf among them.
func (s apiSchema) properties() map[string]apiSchema {
	out := map[string]apiSchema{}
	for _, part := range s.AllOf {
		maps.Copy(out, part.properties())
	}
	maps.Copy(out, s.Properties)

	return out
}

var placeholder = regexp.MustCompile(`\{([^}]+)\}`)

// settingsIn are a call's parameters as settings.
func settingsIn(params apiSchema, path string) map[string]setting {
	inPath := map[string]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(path, -1) {
		inPath[m[1]] = true
	}

	out := map[string]setting{}
	for name, p := range params.properties() {
		s := settingOf(p)
		s.Required = !optional(p.Optional)
		s.Path = inPath[name]
		out[name] = s
	}

	return out
}

// optional reads the description's optional, which is 1 or true.
func optional(v any) bool {
	switch v := v.(type) {
	case float64:
		return v == 1
	case bool:
		return v
	}

	return false
}

// settingOf is one parameter as a setting, its words with how it is written when it is a list of settings of its own.
func settingOf(p apiSchema) setting {
	s := setting{Type: p.Type, Description: oneLine(p.Description), Enum: p.Enum, Default: p.Default, Minimum: p.Minimum, Maximum: p.Maximum}
	if s.Type == "" && len(p.Enum) > 0 {
		s.Type = "string"
	}
	if p.Items != nil {
		items := settingOf(*p.Items)
		s.Items = &items
	}

	var format apiSchema
	switch {
	case len(p.Format) > 0 && json.Unmarshal(p.Format, &format) == nil && len(format.Properties) > 0:
		parts := make([]string, 0, len(format.Properties))
		for _, name := range slices.Sorted(maps.Keys(format.Properties)) {
			sub := format.Properties[name]
			about := strings.TrimSuffix(oneLine(sub.Description), ".")
			if about != "" {
				about = strings.ToLower(about[:1]) + about[1:]
			}
			if len(sub.Enum) > 0 {
				about = joinedBy(about, ": ", orList(sub.Enum))
			}
			parts = append(parts, joinedBy(name, " (", about)+strings.Repeat(")", min(len(about), 1)))
		}
		s.Description = joined(s.Description, fmt.Sprintf("Written as %s, where %s.", p.TypeText, strings.Join(parts, "; ")))
	case p.TypeText == "<calendar-event>":
		s.Description = joined(s.Description, "A calendar event: hourly, daily, weekly, or as systemd writes one, such as mon..fri 02:00.")
	}

	return s
}

// joinedBy is a and b with sep between, or a alone when b is empty.
func joinedBy(a, sep, b string) string {
	if b == "" {
		return a
	}
	if a == "" {
		return b
	}

	return a + sep + b
}

// oneLine is text on one line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
