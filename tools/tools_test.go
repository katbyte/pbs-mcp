package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// kindsOf is every tool's kind by name: read, write or delete.
func kindsOf(t *testing.T) map[string]string {
	t.Helper()

	described, err := Describe(Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, ti := range described {
		kinds[ti.Name] = ti.Kind
	}

	return kinds
}

// listed is every tool a session's server registered, as a client is told of it.
func listed(t *testing.T, s *acctest.Suite) []*mcp.Tool {
	t.Helper()

	res, err := s.Session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	return res.Tools
}

// A session gets the read tools alone until writes are enabled, the delete tools are held back until they are asked for as well, and what is
// registered is told sorted.
func TestASessionReadsUntilItIsToldItMayChangeOrDelete(t *testing.T) {
	t.Parallel()

	kinds := kindsOf(t)
	all := register(t, everything)
	writes := register(t, Options{EnableWrite: true})
	dflt := register(t, Options{})

	if len(all) != len(kinds) || len(dflt) == 0 {
		t.Fatalf("counts all=%d of %d, default=%d", len(all), len(kinds), len(dflt))
	}
	for _, name := range all {
		wantDefault, wantWrites := kinds[name] == "read", kinds[name] != "delete"
		if slices.Contains(dflt, name) != wantDefault {
			t.Errorf("%s (%s) registered with nothing enabled: %v", name, kinds[name], !wantDefault)
		}
		if slices.Contains(writes, name) != wantWrites {
			t.Errorf("%s (%s) registered with --enable-write alone: %v", name, kinds[name], !wantWrites)
		}
	}
	for _, name := range EssentialTools {
		if !slices.Contains(dflt, name) {
			t.Errorf("essential tool %s does not exist, or is no read", name)
		}
	}
	if !slices.IsSorted(dflt) {
		t.Error("registered names not sorted")
	}

	// a delete is a change: enabled without writes, it is refused rather than registering nothing without a word
	if msg := refused(t, Options{EnableDelete: true}); !strings.Contains(msg, "--enable-delete needs --enable-write") {
		t.Errorf("deletes enabled without writes = %q", msg)
	}
	if _, err := Describe(Options{EnableDelete: true}); err == nil {
		t.Error("Describe took deletes enabled without writes")
	}
	// --ask registers nothing of its own, so with no writes there is nothing to ask about
	for _, opts := range []Options{{Ask: true}, {EnableDelete: true, Ask: true}} {
		if msg := refused(t, opts); !strings.Contains(msg, "--ask needs --enable-write") {
			t.Errorf("%+v = %q", opts, msg)
		}
	}
}

// The surface is 163 tools: 68 read, 69 write and 26 delete. A tool added, merged, removed or moved between kinds changes these on purpose, and this is where that is
// said.
func TestTheSurfaceIsTheSizeItIsSaidToBe(t *testing.T) {
	t.Parallel()

	counts := map[string]int{}
	kinds := kindsOf(t)
	for _, kind := range kinds {
		counts[kind]++
	}
	if len(kinds) != 163 || counts["read"] != 68 || counts["write"] != 69 || counts["delete"] != 26 {
		t.Errorf("surface = %d tools: %v, want 163 with 68 read, 69 write, 26 delete", len(kinds), counts)
	}
}

// Every tool tells a client what it changes, without the client reading the text: a read tool says it changes nothing (unless it writes a file on
// this machine, which it does not deny), every write tool says whether it can take away what was there and whether a repeat changes more, from its
// own entry rather than its kind, and every delete is destructive. What a tool risks fits on the question's first line beside the server and the
// tool.
func TestEveryWriteToolIsHinted(t *testing.T) {
	t.Parallel()

	kinds := kindsOf(t)
	seen := map[string]bool{}
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		a := tool.Annotations
		if a == nil || a.DestructiveHint == nil {
			t.Errorf("%s has no annotations", tool.Name)

			continue
		}
		switch kinds[tool.Name] {
		case "read":
			if a.ReadOnlyHint == toolHints[tool.Name].WritesHere || *a.DestructiveHint {
				t.Errorf("%s: read-only %v, destructive %v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint)
			}
		case "write":
			seen[tool.Name] = true
			h, ok := toolHints[tool.Name]
			if !ok {
				t.Errorf("%s is a write tool with no hints of its own", tool.Name)

				continue
			}
			if a.ReadOnlyHint || *a.DestructiveHint == h.Additive || a.IdempotentHint != h.Idempotent || h.WritesHere {
				t.Errorf("%s: read-only %v, destructive %v, idempotent %v; want %+v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint, a.IdempotentHint, h)
			}
		case "delete":
			if a.ReadOnlyHint || !*a.DestructiveHint {
				t.Errorf("%s deletes: read-only %v, destructive %v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint)
			}
		default:
			t.Errorf("%s has no kind", tool.Name)
		}
	}
	for name, h := range toolHints {
		if len(h.Risk) > 70 {
			t.Errorf("%s risks %q: keep it to 70 characters", name, h.Risk)
		}

		switch {
		case kinds[name] == "delete":
			if h != (mcpregistry.Hints{Risk: h.Risk}) || h.Risk == "" {
				t.Errorf("%s deletes, so its hints say only what it risks: %+v", name, h)
			}
		case h.WritesHere:
			if kinds[name] != "read" {
				t.Errorf("%s is a %s tool; it changes nothing on a server", name, kinds[name])
			}
		case !seen[name]:
			t.Errorf("toolHints names %s, which is no write tool", name)
		default:
		}
	}
}

// An allow list asks for tools by name and a deny list takes them away; a pattern that names no tool is refused, so a typo cannot quietly hide one.
func TestToolsAreAskedForAndTakenAwayByName(t *testing.T) {
	t.Parallel()

	got := register(t, Options{Allow: []string{mcpregistry.Essential}})
	want := slices.Clone(EssentialTools)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("essential = %v", got)
	}

	if got = register(t, Options{Allow: []string{"server_*"}}); !slices.Equal(got, []string{"server_access_log", "server_config_get", "server_info", "server_log", "server_report", "server_stats"}) {
		t.Errorf("server_* = %v", got)
	}
	if got = register(t, Options{Toolsets: []string{mcpregistry.All}, Deny: []string{"*_info", "*_list", "*_get", "*_files", "*_content", "audit_*", "server_*"}}); !slices.Equal(got, []string{"task_log"}) {
		t.Errorf("everything that reads but *_info, *_list, *_get, *_files, *_content, audit_* and server_* = %v", got)
	}
	// beside a toolset an allow list adds its tools to it, and core comes with the set
	if got = register(t, Options{Toolsets: []string{"backups"}, Allow: []string{"remote_list"}, Deny: []string{"task_*"}}); !slices.Contains(got, "namespace_list") || !slices.Contains(got, "remote_list") || !slices.Contains(got, "datastore_list") || slices.Contains(got, "task_get") {
		t.Errorf("the backups set with remote_list and without task_* = %v", got)
	}

	if msg := refused(t, Options{Allow: []string{"bogus_*"}}); !strings.Contains(msg, `"bogus_*" matches no tool`) {
		t.Errorf("an allow pattern that matches nothing = %q", msg)
	}
	if msg := refused(t, Options{Deny: []string{"nope"}}); !strings.Contains(msg, `"nope" matches no tool`) {
		t.Errorf("a deny pattern that matches nothing = %q", msg)
	}
}

// Every tool belongs to exactly one toolset, every toolset names only real tools and has its place in the order a listing shows them, and core comes
// along with whatever else is asked for.
func TestEveryToolIsInExactlyOneToolset(t *testing.T) {
	t.Parallel()

	all := register(t, everything)
	seen := map[string]string{}
	for set, members := range Toolsets {
		if !slices.Contains(ToolsetOrder, set) {
			t.Errorf("toolset %s has no place in ToolsetOrder, so a listing leaves its tools out", set)
		}
		for _, m := range members {
			if !slices.Contains(all, m) {
				t.Errorf("toolset %s names %s, which is not a tool", set, m)
			}
			if prev, dup := seen[m]; dup {
				t.Errorf("%s is in both %s and %s", m, prev, set)
			}
			seen[m] = set
		}
	}
	for _, name := range all {
		if seen[name] == "" {
			t.Errorf("%s belongs to no toolset", name)
		}
	}
	for _, set := range ToolsetOrder {
		if _, ok := Toolsets[set]; !ok {
			t.Errorf("ToolsetOrder names %s, which is no toolset", set)
		}
	}

	// a resource family is every tool with that prefix, plus core
	got := register(t, Options{Toolsets: []string{"server"}})
	for _, name := range got {
		if !strings.HasPrefix(name, "server_") && seen[name] != mcpregistry.Core {
			t.Errorf("%s registered for the server family", name)
		}
	}
	if !slices.Contains(got, "server_info") {
		t.Errorf("the server family = %v, want its tools and core's", got)
	}

	// all is everything the kind gates allow
	if got = register(t, Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true}); len(got) != len(register(t, Options{EnableWrite: true})) {
		t.Errorf("all registered %d tools, want %d", len(got), len(register(t, Options{EnableWrite: true})))
	}

	if msg := refused(t, Options{Toolsets: []string{"nope"}}); !strings.Contains(msg, mcpregistry.Core) || !strings.Contains(msg, "server") {
		t.Errorf("the error should name the sets and families: %v", msg)
	}
}

// A session reads the tools it loaded and follows where they point, so a tool names only tools that load with it: its own set's, or core's, which
// comes with every set. A core tool loads on its own by default, so it names only core tools.
func TestAToolNamesOnlyToolsThatLoadWithIt(t *testing.T) {
	t.Parallel()

	all := register(t, everything)
	set := map[string]string{}
	for name, members := range Toolsets {
		for _, m := range members {
			set[m] = name
		}
	}
	word := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		// the description and the input and output schemas' own descriptions
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range word.FindAllString(string(raw), -1) {
			if ref == tool.Name || !slices.Contains(all, ref) {
				continue
			}
			if set[ref] != mcpregistry.Core && set[ref] != set[tool.Name] {
				t.Errorf("%s (%s) names %s, which only %s loads", tool.Name, set[tool.Name], ref, set[ref])
			}
		}
	}
}

// Describe reports the same choice RegisterAll makes, with its kinds and sets, and needs no server.
func TestDescribeListsWhatWouldBeRegisteredWithNoServer(t *testing.T) {
	t.Parallel()

	list, err := Describe(Options{Toolsets: []string{mcpregistry.Core}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(list))
	for _, ti := range list {
		names = append(names, ti.Name)
		if ti.Toolset != mcpregistry.Core {
			t.Errorf("%s reported in %s", ti.Name, ti.Toolset)
		}
		if ti.Description == "" {
			t.Errorf("%s has no description", ti.Name)
		}
		if ti.Kind != "read" {
			t.Errorf("%s is a %s tool in core, which a session loads without asking", ti.Name, ti.Kind)
		}
	}
	if want := register(t, Options{Toolsets: []string{mcpregistry.Core}, EnableWrite: true, EnableDelete: true}); !slices.Equal(names, want) {
		t.Errorf("Describe = %v\nRegisterAll = %v", names, want)
	}
	if _, err := Describe(Options{Allow: []string{"nope"}}); err == nil {
		t.Error("Describe accepted a pattern that matches nothing")
	}

	// with --ask, every tool the other flags register that changes or deletes is listed as asking first, and none more is registered
	kinds := kindsOf(t)
	for _, opts := range []Options{{Toolsets: []string{mcpregistry.All}, EnableWrite: true, Ask: true}, {Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true, Ask: true}} {
		asked, err := Describe(opts)
		plain, _ := Describe(Options{Toolsets: opts.Toolsets, EnableWrite: true, EnableDelete: opts.EnableDelete})
		if err != nil || len(asked) != len(plain) {
			t.Fatalf("Describe(%+v) = %d tools, %d without asking, %v", opts, len(asked), len(plain), err)
		}
		for _, ti := range asked {
			if ti.Asks != (ti.Kind != "read") || ti.Kind == "delete" && !opts.EnableDelete {
				t.Errorf("with %+v, %s (%s) asks: %t", opts, ti.Name, ti.Kind, ti.Asks)
			}
		}
	}
	if all, _ := Describe(everything); len(all) != len(kinds) {
		t.Errorf("everything is %d tools of %d", len(all), len(kinds))
	}

	if fam := FamilyNames(); !slices.Contains(fam, "server") {
		t.Errorf("families = %v", fam)
	}
	if sets := ToolsetNames(); !slices.Contains(sets, mcpregistry.Core) || !slices.IsSorted(sets) {
		t.Errorf("toolset names = %v", sets)
	}
}

// A handler that panics answers its call with an error naming the tool and logs the stack, rather than ending the session: the next call is served.
func TestAPanicInAToolIsAnErrorNotACrash(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		logged strings.Builder
	)
	r := &registry{pbs: unreachable(t), errorLog: func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(&logged, format, args...)
	}}
	type none struct{}
	add(r, mcpregistry.Write, &mcp.Tool{Name: "zzyzx_panic"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, none, error) {
		var found map[string]*struct{ Name string }

		return nil, none{}, errors.New(found["9"].Name) // a nil dereference
	})
	add(r, mcpregistry.Delete, &mcp.Tool{Name: "zzyzx_fine"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, none, error) {
		return nil, none{}, nil
	})

	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	if _, err := r.queued().Register(srv, mcpregistry.Selection{EnableWrite: true, EnableDelete: true}); err != nil {
		t.Fatal(err)
	}
	s := connect(t, srv)

	if msg := s.CallErr(t, "zzyzx_panic", nil); !strings.Contains(msg, "internal error in zzyzx_panic") || !strings.Contains(msg, "nil pointer") {
		t.Errorf("the refusal = %q, want the tool and the panic named", msg)
	}
	s.Call(t, "zzyzx_fine", nil)

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(logged.String(), "internal error in zzyzx_panic") || !strings.Contains(logged.String(), "goroutine") {
		t.Errorf("the panic was logged as %q, want the tool and the stack", logged.String())
	}
}

// sample is arguments a schema takes: each it needs, of its kind, the first allowed value where it names them.
func sample(t *testing.T, schema any) map[string]any {
	t.Helper()

	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var s sampled
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}

	args, ok := s.value().(map[string]any)
	if !ok {
		t.Fatalf("a sample of %s is not an object", raw)
	}

	return args
}

// sampled is a schema, as sample reads it.
type sampled struct {
	Type       any                `json:"type"`
	Enum       []any              `json:"enum"`
	Minimum    *float64           `json:"minimum"`
	Properties map[string]sampled `json:"properties"`
	Required   []string           `json:"required"`
}

// kind is the schema's type, the first that is not null when it names several.
func (s sampled) kind() string {
	switch t := s.Type.(type) {
	case string:
		return t
	case []any:
		for _, one := range t {
			if one != "null" {
				return fmt.Sprint(one)
			}
		}
	}

	return ""
}

// value is a value the schema takes.
func (s sampled) value() any {
	switch {
	case len(s.Enum) > 0:
		return s.Enum[0]
	case s.kind() == "object":
		out := map[string]any{}
		for _, name := range s.Required {
			out[name] = s.Properties[name].value()
		}

		return out
	case s.kind() == "integer" || s.kind() == "number":
		if s.Minimum != nil {
			return *s.Minimum
		}

		return 1
	case s.kind() == "boolean":
		return true
	case s.kind() == "array":
		return []any{}
	}

	return "sample"
}

// propertiesOf is the names a tool's input or answer schema says it has.
func propertiesOf(t *testing.T, schema any) map[string]any {
	t.Helper()

	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}

	return s.Properties
}

// Every list pages the same way, so a client that has paged one can page them all: it takes limit and offset, and answers total, offset and
// next_offset.
func TestEveryListPagesTheSameWay(t *testing.T) {
	t.Parallel()

	lists := 0
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		if !strings.HasSuffix(tool.Name, "_list") {
			continue
		}
		lists++
		takes, answers := propertiesOf(t, tool.InputSchema), propertiesOf(t, tool.OutputSchema)
		for _, name := range []string{"limit", "offset"} {
			if takes[name] == nil {
				t.Errorf("%s does not take %s", tool.Name, name)
			}
		}
		for _, name := range []string{"total", "offset", "next_offset"} {
			if answers[name] == nil {
				t.Errorf("%s does not answer %s", tool.Name, name)
			}
		}
	}
	if lists == 0 {
		t.Error("no list was found to hold to the rule")
	}
}

// A tool's schemas are built when it is first called, so one that cannot be built would fail its first caller and not the start: every one is built
// here instead.
func TestEveryToolsSchemasBuild(t *testing.T) {
	t.Parallel()

	if err := described(everything).CheckSchemas(); err != nil {
		t.Error(err)
	}
}

// What the registry leaves uncleaned, and where it blanks what an address carries, is named by the fields the tools answer: a name no tool answers is
// left from a rename, and protects nothing.
func TestEveryAnswerNameTheCleaningIsToldOfIsOneAToolAnswers(t *testing.T) {
	t.Parallel()

	reg := described(everything)
	if unused := reg.LeaveAsIsUnused(); len(unused) > 0 {
		t.Errorf("handles names %v, which no tool answers", unused)
	}
	if unused := reg.BlankAddressesUnused(); len(unused) > 0 {
		t.Errorf("serverSaid names %v, which no tool answers", unused)
	}
}

// Every tool says the server refused it, in the client's words for why, and does not quote the token's secret: a token that is wrong or has lost its
// role is the commonest thing to go wrong.
func TestEveryToolSaysWhenTheServerRefusesIt(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Unauthorized()
	s := session(t, srv, everything)
	_, secret, _ := strings.Cut(pbstest.Token, ":")
	args := callable(t)
	schemas := map[string]any{}
	for _, tool := range listed(t, s) {
		schemas[tool.Name] = tool.InputSchema
	}
	for _, name := range s.ToolNames(t) {
		sent, ok := args[name]
		if !ok {
			sent = sample(t, schemas[name])
		}
		if msg := s.CallErr(t, name, sent); !strings.Contains(msg, "the API token was refused") || strings.Contains(msg, secret) {
			t.Errorf("%s with a refused token = %q", name, msg)
		}
	}
}

// callable is arguments that get each tool past its own checks to the server, for the tools whose sample (sample) would not.
func callable(t *testing.T) map[string]map[string]any {
	t.Helper()

	pw := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(pw, []byte("made-up-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return map[string]map[string]any{
		"task_get": {"upid": backupUPID}, "task_log": {"upid": backupUPID}, "task_stop": {"upid": backupUPID},
		"namespace_list": {"datastore": "backups"}, "backup_group_list": {"datastore": "backups"}, "backup_snapshot_list": {"datastore": "backups"},
		"backup_snapshot_protect": {"datastore": "backups", "backup_type": "vm", "backup_id": "100", "backup_time": "1797720242", "protected": true},
		"backup_snapshot_delete":  {"datastore": "backups", "backup_type": "vm", "backup_id": "100", "backup_time": "1797720242"},
		"gc_run":                  {"datastore": "backups"}, "verify_job_run": {"id": "verify-all"}, "prune_job_run": {"id": "prune-daily"}, "sync_job_run": {"id": "copy-offsite"},
		"token_create": {"user": "audit@pbs", "name": "reader"}, "token_update": {"user": "audit@pbs", "name": "reader", "comment": "x"}, "token_delete": {"user": "audit@pbs", "name": "reader"},
		"backup_token_create": {"user": "pve@pbs", "datastore": "backups"},
		"backup_group_update": {"datastore": "backups", "backup_type": "vm", "backup_id": "100", "owner": "pve@pbs!backup"}, "backup_group_delete": {"datastore": "backups", "backup_type": "vm", "backup_id": "100"},
		"backup_notes_get": {"datastore": "backups", "backup_type": "vm", "backup_id": "100"}, "backup_notes_set": {"datastore": "backups", "backup_type": "vm", "backup_id": "100", "notes": "x"},
		"backup_snapshot_files": {"datastore": "backups", "backup_type": "vm", "backup_id": "100", "backup_time": "2026-12-22T06:50:21Z"},
		"backup_prune":          {"datastore": "backups", "keep_last": 3}, "namespace_move": {"datastore": "backups", "namespace": "lab", "to": "old"},
		"datastore_sync":     {"direction": "pull", "datastore": "archive", "remote_datastore": "backups"},
		"certificate_upload": {"certificates": "-----BEGIN CERTIFICATE-----\nmade-up\n-----END CERTIFICATE-----\n"}, "service_control": {"service": "proxmox-backup-proxy", "action": "reload"},
		"tape_drive_control": {"drive": "vtape", "action": "rewind"}, "tape_label": {"drive": "vtape", "label": "vt0009"}, "tape_media_update": {"label": "vt0001", "status": "full"},
		"tape_key_create": {"password_file": pw, "hint": "the lab one"}, "tape_key_restore": {"drive": "vtape", "password_file": pw},
	}
}

// sampleRecords is a list of one record, named every way a record is named as the sample (sample) and the hand-made arguments (callable) name it.
const sampleRecords = `[{"name":"sample","id":"sample","store":"sample","realm":"sample","userid":"sample","tokenid":"audit@pbs!reader","fingerprint":"sample","label-text":"sample","iface":"sample","backup-type":"vm","backup-id":"100","backup-time":1797720242,"ns":""}]`

// A call given dry_run, or a call of a tool that takes confirm made without it, changes nothing: it sends the server no change, only reads and, for a
// change the server can itself try out, the change marked as a dry run. --ask relies on it, and puts no such call to the person.
func TestADryRunOrAMissingConfirmChangesNothing(t *testing.T) {
	t.Parallel()

	args := callable(t)
	schemas := map[string]any{}
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		schemas[tool.Name] = tool.InputSchema
	}

	tried := map[string]int{}
	for name, schema := range schemas {
		properties := propertiesOf(t, schema)
		for _, how := range []string{"dry_run", "confirm"} {
			if _, takes := properties[how]; !takes {
				continue
			}
			tried[how]++

			sent := maps.Clone(args[name])
			if sent == nil {
				sent = sample(t, schema)
			}
			delete(sent, "confirm")
			delete(sent, "dry_run")
			if how == "dry_run" {
				sent["dry_run"] = true
			}

			// every call answers nothing, then a list of one record named as the sample names things, so a tool goes as far as it can each way
			for _, answer := range []string{"null", sampleRecords} {
				srv := pbstest.New(t)
				srv.Answer("*", answer)
				_, _ = session(t, srv, everything).Session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: sent})
				for _, call := range srv.Requests("*") {
					if call.Method != http.MethodGet && call.Query.Get("dry-run") != "true" && !acctest.BoolOf(call.Sent()["dry-run"]) {
						t.Errorf("%s with %s %v sent %s %s", name, how, acctest.BoolOf(sent["dry_run"]), call.Method, call.Path)
					}
				}
			}
		}
	}
	if tried["dry_run"] < 50 || tried["confirm"] < 10 {
		t.Errorf("only %d tools take dry_run and %d confirm", tried["dry_run"], tried["confirm"])
	}
}
