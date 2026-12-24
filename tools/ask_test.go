package tools

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/go-kt/httpc"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// asking is every tool, each that changes or deletes asking first.
var asking = Options{EnableWrite: true, EnableDelete: true, Ask: true}

// asked is a client whose user answers every question the same way, and what it was asked.
type asked struct {
	session *mcp.ClientSession
	mu      sync.Mutex
	asked   []string
}

// asker connects a client to a server registering every tool the options let in, whose user answers each question with say; with no say the client
// cannot ask its user at all.
func asker(t *testing.T, srv *pbstest.Server, opts Options, say string) *asked {
	t.Helper()

	m := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(m, srv.Client(), opts); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := m.Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}

	a := &asked{}
	client := &mcp.ClientOptions{}
	if say != "" {
		client.ElicitationHandler = func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			a.mu.Lock()
			defer a.mu.Unlock()

			a.asked = append(a.asked, req.Params.Message)

			return &mcp.ElicitResult{Action: say}, nil
		}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, client).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	a.session = cs

	return a
}

// call is what a tool answered, as text, and whether it was an error.
func (a *asked) call(t *testing.T, name string, args map[string]any) (text string, failed bool) {
	t.Helper()

	res, err := a.session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}

	return b.String(), res.IsError
}

// questions is what the user was asked so far.
func (a *asked) questions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]string(nil), a.asked...)
}

// With --ask, a change is put to the person at the client first, and made only on a yes. A read is never asked about.
func TestAChangeIsAskedAboutFirst(t *testing.T) {
	t.Parallel()

	const made = "POST /admin/datastore/backups/namespace"
	args := map[string]any{"datastore": "backups", "namespace": "pve/b"}

	srv := withStores(t)
	yes := asker(t, srv, asking, "accept")
	if text, failed := yes.call(t, "namespace_list", map[string]any{"datastore": "backups"}); failed || len(yes.questions()) != 0 {
		t.Errorf("a read = %s, asking %q", text, yes.questions())
	}
	if text, failed := yes.call(t, "namespace_create", args); failed || len(srv.Requests(made)) != 1 {
		t.Errorf("a change said yes to = %s, sent %d", text, len(srv.Requests(made)))
	}
	if q := yes.questions(); len(q) != 1 || !strings.Contains(q[0], "namespace_create") || !strings.Contains(q[0], "pve/b") {
		t.Errorf("asked %q", q)
	}

	// a call the tool would refuse is refused before anyone is asked
	for _, sent := range []map[string]any{{"datastore": "backups", "namespace": "pve/b", "zzyzx": true}, {"datastore": "backups"}} {
		if text, failed := yes.call(t, "namespace_create", sent); !failed || len(yes.questions()) != 1 || len(srv.Requests(made)) != 1 {
			t.Errorf("a call the tool does not take = %s, asking %q", text, yes.questions())
		}
	}

	for say, says := range map[string]string{"decline": "did not say yes", "cancel": "did not say yes", "": "cannot ask its user"} {
		srv := withStores(t)
		text, failed := asker(t, srv, asking, say).call(t, "namespace_create", args)
		if !failed || !strings.Contains(text, says) || len(srv.Requests(made)) != 0 {
			t.Errorf("a change answered %q = %s, sent %d", say, text, len(srv.Requests(made)))
		}
	}
}

// A call that only says what it would do is not asked about: a dry run, and a delete not given confirm. The person is not shown confirm.
func TestAPreviewIsNotAskedAbout(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	a := asker(t, srv, asking, "accept")
	if text, failed := a.call(t, "namespace_create", map[string]any{"datastore": "backups", "namespace": "pve/b", "dry_run": true}); failed || len(a.questions()) != 0 || len(srv.Requests("POST /admin/datastore/backups/namespace")) != 0 {
		t.Errorf("a dry run = %s, asking %q", text, a.questions())
	}
	if text, failed := a.call(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve/a", "delete_backups": true}); failed || !strings.Contains(text, "would_go") || len(a.questions()) != 0 {
		t.Errorf("a delete not given confirm = %s, asking %q", text, a.questions())
	}

	srv.Answer("DELETE /admin/datastore/backups/namespace", `{"removed-groups":0,"removed-snapshots":0,"protected-snapshots":0}`)
	a.call(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve/a", "delete_backups": true, "confirm": true})
	if q := a.questions(); len(q) != 1 || !strings.Contains(q[0], "namespace_delete") || strings.Contains(q[0], "confirm") {
		t.Errorf("asked %q", q)
	}
}

// --ask registers nothing of its own: beside --enable-write alone a change is asked about, and there is no delete to ask about.
func TestAskOnlyAsksAboutWhatTheFlagsRegister(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	a := asker(t, srv, Options{EnableWrite: true, Ask: true}, "decline")
	if text, failed := a.call(t, "namespace_create", map[string]any{"datastore": "backups", "namespace": "pve/b"}); !failed || !strings.Contains(text, "did not say yes") || len(a.questions()) != 1 {
		t.Errorf("a change said no to = %s, asking %q", text, a.questions())
	}
	if calls := srv.Calls(); slices.ContainsFunc(calls, func(call string) bool { return !strings.HasPrefix(call, "GET ") }) {
		t.Errorf("what was said no to was sent: %q", calls)
	}

	listed, err := a.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(listed.Tools, func(tool *mcp.Tool) bool { return strings.HasSuffix(tool.Name, "_delete") }) {
		t.Error("a delete was registered with no --enable-delete")
	}
}

// A tool whose change is more or less than its kind says tells the person so in its own words, and one whose risk lies in how it is called tells
// what is at stake in that call. It is on the first line, which a client that cuts a question short still shows.
func TestAQuestionSaysWhatTheChangeRisks(t *testing.T) {
	t.Parallel()

	a := asker(t, withStores(t), asking, "decline")
	for _, c := range []struct {
		tool string
		args map[string]any
		says string
	}{
		{"namespace_create", map[string]any{"datastore": "backups", "namespace": "pve/b"}, "It only adds."},
		{"tape_format", map[string]any{"drive": "lto1", "confirm": true}, toolHints["tape_format"].Risk},
		{"namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve/a", "delete_backups": true, "confirm": true}, "Its backups, and those under it, go too, for good."},
		{"namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve/a", "confirm": true}, "It stays if any backup is in it or under it."},
		{"datastore_sync", map[string]any{"direction": "pull", "datastore": "archive", "remote_datastore": "backups", "remove_vanished": true}, "Backups the source no longer has go from the copy, for good."},
		{"datastore_sync", map[string]any{"direction": "pull", "datastore": "archive", "remote_datastore": "backups"}, "It only adds to the copy."},
		{"service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "start"}, "It only starts the service."},
		{"service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "restart"}, toolHints["service_control"].Risk},
	} {
		before := len(a.questions())
		a.call(t, c.tool, c.args)
		if q := a.questions(); len(q) != before+1 || !strings.HasSuffix(strings.Split(q[before], "\n")[0], "? "+c.says) {
			t.Errorf("%s %v asked %q, want it to say %q", c.tool, c.args, q[before:], c.says)
		}
	}
}

// The person is shown what a call was given, but never a secret in it. How the question is worded is go-kt's, and not held here.
func TestAQuestionShowsNoSecret(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	a := asker(t, srv, asking, "decline")
	a.call(t, "notification_target_create", map[string]any{"name": "gotify-ops", "type": "gotify", "settings": map[string]any{"server": "https://gotify.example.net", "token": "made-up-gotify-token"}}) //nolint:gosec // G101: a made-up token for a made-up server
	if q := a.questions(); len(q) != 1 || strings.Contains(q[0], "made-up-gotify-token") || !strings.Contains(q[0], "gotify-ops") {
		t.Errorf("asked %q", q)
	}

	// a secret file's path is no secret, and the person is to see where the secret goes
	a.call(t, "token_create", map[string]any{"user": "audit@pbs", "name": "reader", "secret_file": "/srv/keys/reader.token"}) //nolint:gosec // G101: a made-up path, not a credential
	if q := a.questions(); len(q) != 2 || !strings.Contains(q[1], "secret_file: /srv/keys/reader.token") {
		t.Errorf("asked %q", q)
	}
}

// Every argument shown though named like a credential is a file's path that its tool takes, and every such path is shown, so the list keeps up
// with the tools.
func TestEveryShownArgumentIsAFilesPath(t *testing.T) {
	t.Parallel()

	want := map[string][]string{}
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		for name := range propertiesOf(t, tool.InputSchema) {
			if strings.HasSuffix(name, "_file") && httpc.SecretName(name) {
				want[tool.Name] = append(want[tool.Name], name)
			}
		}
		slices.Sort(want[tool.Name])
	}

	got := map[string][]string{}
	for name, args := range shownArguments {
		got[name] = slices.Sorted(slices.Values(args))
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("shownArguments = %v, want %v", got, want)
	}
}
