package tools

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// settingsText is what each call that makes or changes a setting takes, as the server describes it, cut to what a caller needs: its kind, words,
// allowed values, limits and default. It is made from api-defs by TestTheSettingsAreTheServersOwn with -update, so it moves with the server.
//
//go:embed settings.json
var settingsText []byte

// setting is one setting a call takes, as a JSON schema property.
type setting struct {
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Default     any      `json:"default,omitempty"`
	Minimum     *float64 `json:"minimum,omitempty"`
	Maximum     *float64 `json:"maximum,omitempty"`
	Items       *setting `json:"items,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Path        bool     `json:"path,omitempty"`
}

// callSettings are the settings of every call settings.json has, by call ("POST /config/verify"), then by the server's name for each.
var callSettings = sync.OnceValue(func() map[string]map[string]setting {
	var all map[string]map[string]setting
	if err := json.Unmarshal(settingsText, &all); err != nil {
		panic(fmt.Sprintf("settings.json does not read: %v", err))
	}

	return all
})

// settingsOf are the settings a call takes, less those named: its path's and the ones the tool takes on their own. A call settings.json does not have
// is a mistake in the tools, which TestEveryKindsCallsAreDescribed finds first.
func settingsOf(call string, without ...string) map[string]setting {
	all, ok := callSettings()[call]
	if !ok {
		panic(fmt.Sprintf("settings.json has no %s: run go test ./tools/ -run TestTheSettingsAreTheServersOwn -update", call))
	}

	out := maps.Clone(all)
	maps.DeleteFunc(out, func(name string, s setting) bool { return s.Path || name == "digest" || slices.Contains(without, name) })

	return out
}

// schemaOf is the settings as a JSON schema object: the server's own words for each, and which it needs.
func schemaOf(settings map[string]setting, about string) map[string]any {
	props := map[string]any{}
	required := []string{}
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		s := settings[name]
		props[name] = s.property()
		if s.Required {
			required = append(required, name)
		}
	}

	out := map[string]any{"type": "object", "description": about, "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}

	return out
}

// property is a setting as a JSON schema property.
func (s setting) property() map[string]any {
	p := map[string]any{}
	if s.Type != "" {
		p["type"] = s.Type
	}
	// the default goes in the words alone: a schema's default is filled in by the client library, so an update would send every one unasked
	if d := s.Description; s.Default != nil {
		p["description"] = joined(d, fmt.Sprintf("Default %v.", s.Default))
	} else if d != "" {
		p["description"] = d
	}
	if len(s.Enum) > 0 {
		p["enum"] = s.Enum
	}
	if s.Minimum != nil {
		p["minimum"] = *s.Minimum
	}
	if s.Maximum != nil {
		p["maximum"] = *s.Maximum
	}
	if s.Items != nil {
		p["items"] = s.Items.property()
	}

	return p
}

// names are the settings' names, sorted, for a refusal.
func names(settings map[string]setting) string {
	return strings.Join(slices.Sorted(maps.Keys(settings)), ", ")
}
