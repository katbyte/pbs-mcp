//go:build acceptance

// The binary, not the package. Everything else in this suite drives tools.RegisterAll in process, which is every line of tool code the binary runs;
// what it never touches is the thin layer around it: stdio framing, the flags and environment reaching the server, the HTTP routes, and what a bad
// start says. Those break silently: a stray line on stdout corrupts the protocol and a client simply fails to connect, with every other test green.
//
// So this is a smoke test: the real binary, built from this checkout, spoken to the way a client speaks to it, against the same server.
package tools_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// binary is pbs-mcp built from this checkout, once for the run, so the tests speak to the code in the tree and not to whatever is installed.
var binary = &acctest.Binary{Root: "../..", Name: "pbs-mcp", CoverPkg: "./tools/...,./cli/...,./sdk/..."}

// serverEnv is the environment a client would give the binary: the server under test, its fingerprint, and the admin token.
func serverEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return acctest.BareEnv(t, append([]string{"PBS_SERVER=" + world.URL, "PBS_TOKEN=" + world.AdminToken, "PBS_FINGERPRINT=" + world.Fingerprint}, extra...)...)
}

// stdio starts "pbs-mcp serve" as a client does, in an empty folder, and connects an MCP session over its stdin and stdout, keeping everything
// the process wrote to each stream so a test can read them.
func stdio(t *testing.T, env []string, args ...string) (session *mcp.ClientSession, wrote, wroteErr *acctest.Output) {
	t.Helper()

	return binary.Stdio(t, "", env, append([]string{"serve"}, args...)...)
}

// through calls a tool that takes no arguments over the session and returns what it answered, held to what the tool says it answers.
func through(t *testing.T, session *mcp.ClientSession, tool string) map[string]any {
	t.Helper()

	out, err := acctest.Over(t.Context(), session).Invoke(tool, nil)
	if err != nil {
		t.Fatalf("through the binary: %v", err)
	}

	return out
}

// said is the text of a tool's answer.
func said(res *mcp.CallToolResult) string {
	var text strings.Builder
	for _, content := range res.Content {
		if piece, isText := content.(*mcp.TextContent); isText {
			text.WriteString(piece.Text)
		}
	}

	return text.String()
}

// reachedThrough says whether server_info through a session answers for the test server with the admin token, which proves the address, the
// fingerprint and the token all reached the client the binary made.
func reachedThrough(t *testing.T, session *mcp.ClientSession) bool {
	t.Helper()

	info := through(t, session, "server_info")
	privs, ok := info["privileges"].(map[string]any)

	return ok && strings.EqualFold(acctest.Str(info["fingerprint"]), world.Fingerprint) && strings.HasPrefix(acctest.Str(info["version"]), "4.2.") && slices.Contains(acctest.Texts(privs["/"]), "Datastore.Modify")
}

// MCP over stdio uses stdout for the protocol: one line of anything else - a print, a log line, a cobra message - corrupts the stream, and the client
// fails to connect with every test still green. So the binary is run at the most verbose log level and every line it writes to stdout is checked.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinarySpeaksOnlyTheProtocolOnStdout(t *testing.T) {
	live(t)

	session, out, errOut := stdio(t, serverEnv(t, "PBS_LOG=TRACE"), "--toolsets", "all")

	if !reachedThrough(t, session) {
		t.Error("server_info through the binary does not answer for the test server with the admin token")
	}
	if err := session.Close(); err != nil {
		t.Errorf("closing the session: %v", err)
	}

	for i, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var msg struct {
			JSONRPC string `json:"jsonrpc"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Fatalf("stdout line %d is not a protocol message, which breaks the stream: %q", i+1, line)
		}
	}
	// the logging that must not be on stdout does happen, on stderr: the version it started as first, the start, and the traffic at trace. The
	// harness fails the test if a token's secret is in any of it
	logged := errOut.String()
	if !strings.Contains(logged, "registered") || !strings.Contains(logged, "/api2/json/version") {
		t.Errorf("stderr has no start line and no traffic at trace level: %q", logged)
	}
	if first, _, _ := strings.Cut(logged, "\n"); !strings.Contains(first, `msg="pbs-mcp `) || !strings.HasSuffix(first, ` starting"`) {
		t.Errorf("stderr does not open with the version the binary started as: %q", first)
	}
}

// core is the tools every session gets, sorted, and defaults those it gets with nothing asked for: core's and the audits.
var (
	core     = []string{"datastore_list", "server_info", "task_get", "task_list", "task_log"}
	defaults = []string{"audit_all", "audit_backups", "audit_jobs", "audit_space", "audit_tasks", "datastore_list", "server_info", "task_get", "task_list", "task_log"}
)

// The flags and the environment have to reach the running server, not just parse: what a client lists is what was asked for.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryRegistersWhatTheFlagsAsk(t *testing.T) {
	live(t)

	for _, c := range []struct {
		name string
		env  []string
		args []string
		want []string
	}{
		{name: "the default sets are core and the audits", want: defaults},
		{name: "a family from the environment, with core beside it", env: []string{"PBS_TOOLSETS=remote"}, want: append([]string{"remote_get", "remote_list"}, core...)},
		{name: "--allow-tools alone is only the tools it names", args: []string{"--allow-tools", "server_i*"}, want: []string{"server_info"}},
		{name: "--deny-tools takes away", args: []string{"--toolsets", "all", "--deny-tools", "*_list,*_get,*_log,*_info,*_files,*_content,server_*"}, want: []string{"audit_all", "audit_backups", "audit_jobs", "audit_space", "audit_tasks"}},
		{name: "--deny-tools from the environment", env: []string{"PBS_DENY_TOOLS=*_info,task_*"}, want: []string{"audit_all", "audit_backups", "audit_jobs", "audit_space", "audit_tasks", "datastore_list"}},
		{name: "writes and deletes when asked", args: []string{"--allow-tools", "*_snapshot_delete,task_*", "--enable-write", "--enable-delete"}, want: []string{"backup_snapshot_delete", "task_get", "task_list", "task_log", "task_stop"}},
		{name: "the same, each asking first", args: []string{"--allow-tools", "*_snapshot_delete,task_*", "--enable-write", "--enable-delete", "--ask"}, want: []string{"backup_snapshot_delete", "task_get", "task_list", "task_log", "task_stop"}},
	} {
		t.Run(c.name, func(t *testing.T) { //nolint:paralleltest // as the test
			// an empty folder and an empty home: only the flags and the environment under test decide what is registered
			session, _, _ := stdio(t, serverEnv(t, c.env...), c.args...)
			slices.Sort(c.want)
			if listed := acctest.ToolNamesOf(t, session); !slices.Equal(listed, c.want) {
				t.Errorf("registered %v, want %v", listed, c.want)
			}
		})
	}
}

// A .pbs-mcp in the home folder is how the binary is configured without putting a token in .mcp.json, and --config names another to read in its
// place. One in the folder the binary is started in is not read: nothing left in a project can say where a token goes.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryReadsTheSettingsFileAtHomeOrTheOneNamed(t *testing.T) {
	live(t)

	settings := "SERVER=" + world.URL + "\nTOKEN='" + world.AdminToken + "'\nPBS_FINGERPRINT=" + world.Fingerprint + "\nTOOLSETS=remote\nLOG=trace\n"
	write := func(dir, name string) string {
		t.Helper()

		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}

		return path
	}

	// nothing in the environment: the file is all it has
	home := t.TempDir()
	write(home, ".pbs-mcp")
	for name, start := range map[string]func() (*mcp.ClientSession, *acctest.Output){
		"the one at home": func() (*mcp.ClientSession, *acctest.Output) {
			session, _, logged := stdio(t, acctest.BareEnv(t, "HOME="+home))

			return session, logged
		},
		"the one --config names": func() (*mcp.ClientSession, *acctest.Output) {
			session, _, logged := stdio(t, acctest.BareEnv(t), "--config", write(t.TempDir(), "work"))

			return session, logged
		},
	} {
		session, logged := start()
		if listed := acctest.ToolNamesOf(t, session); !slices.Contains(listed, "remote_list") || len(listed) != len(core)+2 {
			t.Errorf("the toolset in %s was not used: %v", name, listed)
		}
		if !reachedThrough(t, session) {
			t.Errorf("the address, the fingerprint and the token in %s did not reach the client", name)
		}
		// how much is logged is a setting too: at trace, every call is
		if !strings.Contains(logged.String(), "/api2/json/version") {
			t.Errorf("the log level in %s was not used: %q", name, logged)
		}
	}

	// started in the folder that holds one, with an empty home, it has no server
	if _, stderr, err := binary.Run(t, home, acctest.BareEnv(t), "serve"); err == nil || !strings.Contains(stderr, "server parameter can't be empty") {
		t.Errorf("started in a folder holding a settings file: %v\n%s", err, stderr)
	}
}

// --listen has to serve the protocol at /mcp behind the bearer check, answer the health probe a container watches, stay up, and shut down when asked.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryServesHTTP(t *testing.T) {
	const token = "zzyzx-binary-token" //nolint:gosec // G101: a made-up value for the throwaway server, which is no credential of anything real

	live(t)

	ctx := context.WithoutCancel(t.Context())
	base, errOut, stop := binary.HTTP(t, "", serverEnv(t), "serve", "--auth-token", token, "--toolsets", "all")

	// get answers the status and the challenge, if any
	get := func(path, auth string) (status int, challenge string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Fatal(err)
		}

		return res.StatusCode, res.Header.Get("WWW-Authenticate")
	}

	t.Run("the endpoint is behind the bearer check", func(t *testing.T) { //nolint:paralleltest // each step needs the one before it
		if status, challenge := get("/mcp", ""); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with no token = %d, want 401", status)
		} else if !strings.Contains(challenge, "Bearer") {
			t.Errorf("no Bearer challenge: %q", challenge)
		}
		if status, _ := get("/mcp", "Bearer nope"); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with the wrong token = %d, want 401", status)
		}
		// the server's own token is not the one this endpoint takes
		if status, _ := get("/mcp", "Bearer "+world.AdminToken); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with the server's token = %d, want 401", status)
		}
		if status, _ := get("/nope", "Bearer "+token); status != http.StatusNotFound {
			t.Errorf("GET /nope = %d, want 404", status)
		}
	})

	// the session stays open through the shutdown below, as a client that is still connected when the container is stopped would
	var session *mcp.ClientSession
	t.Run("and serves the protocol with it", func(t *testing.T) { //nolint:paralleltest // each step needs the one before it
		var err error
		session, err = mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: acctest.Bearer(token)}}, nil)
		if err != nil {
			t.Fatalf("connecting over HTTP: %v\n%s", err, errOut)
		}
		t.Cleanup(func() { _ = session.Close() })

		if !reachedThrough(t, session) { //nolint:contextcheck // the helper asks with the test's own context, which outlives this one's deadline for starting the binary
			t.Error("server_info over HTTP does not answer for the test server with the admin token")
		}
	})

	t.Run("and shuts down when asked, with a client still connected", func(t *testing.T) { //nolint:paralleltest // each step needs the one before it
		if session == nil {
			t.Skip("no session to hold open")
		}
		// a container gets ten seconds to stop before it is killed, so this one gets five
		if err := stop(5 * time.Second); err != nil {
			t.Errorf("asked to stop with a client connected: %v\n%s", err, errOut)
		}
	})
}

// A start that cannot work has to say so and stop. A client waiting on stdio sees nothing at all otherwise, and a container restarts in a loop.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryRefusesAStartItCannotMake(t *testing.T) {
	live(t)

	wrongHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrongHome, ".pbs-mcp"), []byte("READ_ONLY=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		env  []string
		args []string
		says string
	}{
		{name: "no server", env: acctest.BareEnv(t), says: "server parameter can't be empty"},
		{name: "no token", env: acctest.BareEnv(t, "PBS_SERVER="+world.URL), says: "token parameter can't be empty"},
		{name: "a token without its secret", env: acctest.BareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+testenv.Admin), says: "secret"},
		{name: "a fingerprint that is not one", env: acctest.BareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+world.AdminToken, "PBS_FINGERPRINT=zzyzx"), says: "fingerprint"},
		{name: "a settings file with a name that is no setting", env: serverEnv(t, "HOME="+wrongHome), says: "READ_ONLY in " + filepath.Join(wrongHome, ".pbs-mcp") + " names no setting"},
		{name: "a setting that is not a value its flag takes", env: serverEnv(t, "PBS_ASK=maybe"), says: "PBS_ASK is not a value --ask takes"},
		{name: "a log level that is none", env: serverEnv(t, "PBS_LOG=zzyzx"), says: "PBS_LOG is not a value --log takes"},
		{name: "--listen with no auth token", args: []string{"--listen", "127.0.0.1:0"}, says: "--auth-token"},
		{name: "a toolset that does not exist", args: []string{"--toolsets", "zzyzx"}, says: "zzyzx"},
		{name: "an allow pattern matching nothing", args: []string{"--allow-tools", "zzyzx_*"}, says: "zzyzx_*"},
		{name: "deleting with no leave to change", args: []string{"--enable-delete"}, says: "--enable-delete needs --enable-write"},
		{name: "--read-only, which is gone", args: []string{"--read-only"}, says: "unknown flag: --read-only"},
		{name: "asking with nothing to ask about", args: []string{"--ask"}, says: "--ask needs --enable-write"},
		{name: "a flag there is none of", args: []string{"--zzyzx"}, says: "zzyzx"},
	} {
		t.Run(c.name, func(t *testing.T) { //nolint:paralleltest // as the test
			env := c.env
			if env == nil {
				env = serverEnv(t)
			}
			// a bad start has to fail, not hang: the harness stops one still running after a minute, and says so
			stdout, stderr, err := binary.Run(t, "", env, append([]string{"serve"}, c.args...)...)
			out := stdout + stderr
			if err == nil {
				t.Errorf("exited 0, want a refusal: %s", out)
			}
			if !strings.Contains(out, c.says) {
				t.Errorf("said %q, want it to name %q", out, c.says)
			}
		})
	}
}

// The server is asked nothing at start, so a token that is wrong is not a start the binary refuses: it is what the first tool says, in words a person
// can act on and with no secret in them.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinarySaysTheTokenIsWrongWhenAToolIsCalled(t *testing.T) {
	const wrong = "0f0e0d0c-zzyz-4zzy-8zzy-zzyzxzzyzxzz"

	live(t)

	session, out, errOut := stdio(t, acctest.BareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+testenv.Admin+":"+wrong, "PBS_FINGERPRINT="+world.Fingerprint))
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "server_info"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("server_info with a wrong token answered %v", res.StructuredContent)
	}
	if text := said(res); !strings.Contains(text, "the API token was refused") || !strings.Contains(text, "could not be asked") {
		t.Errorf("with a wrong token the binary says %q", text)
	}
	if strings.Contains(said(res)+out.String()+errOut.String(), wrong) {
		t.Error("the secret that was refused is repeated in what the binary wrote")
	}
}

// With --ask, a client that cannot ask its user is refused each change, and the server never sees it.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryRefusesAChangeItCannotAskAbout(t *testing.T) {
	live(t)

	session, _, _ := stdio(t, serverEnv(t), "--enable-write", "--enable-delete", "--ask", "--allow-tools", "namespace_*")
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "namespace_create", Arguments: map[string]any{"datastore": testenv.Archive, "namespace": "never-asked"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(said(res), "cannot ask its user") {
		t.Fatalf("a change with no way to ask = %q", said(res))
	}

	listed, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "namespace_list", Arguments: map[string]any{"datastore": testenv.Archive}})
	if err != nil {
		t.Fatal(err)
	}
	if listed.IsError || strings.Contains(said(listed), "never-asked") {
		t.Errorf("the namespaces after = %q", said(listed))
	}
}

// Over HTTP, with --ask, a client that can ask its user puts each change to them: a no leaves the server as it was, and a yes makes the change and
// then the delete that puts it back.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryAsksOverHTTP(t *testing.T) {
	const token, ns = "zzyzx-asking-token", "asked-over-http" //nolint:gosec // G101: a made-up value for the throwaway server, which is no credential of anything real
	ctx := context.WithoutCancel(t.Context())

	live(t)

	base, errOut, _ := binary.HTTP(t, "", serverEnv(t), "serve", "--auth-token", token, "--enable-write", "--enable-delete", "--ask", "--allow-tools", "namespace_*")

	// the user answers what say holds, and every question is kept
	var mu sync.Mutex
	say, asked := "decline", []string{}
	answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		mu.Lock()
		defer mu.Unlock()

		asked = append(asked, req.Params.Message)

		return &mcp.ElicitResult{Action: say}, nil
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: answer}).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: acctest.Bearer(token)}}, nil)
	if err != nil {
		t.Fatalf("connecting over HTTP: %v\n%s", err, errOut)
	}
	t.Cleanup(func() { _ = session.Close() })

	call := func(name string, args map[string]any) (text string, failed bool) {
		t.Helper()

		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		return said(res), res.IsError
	}
	there := func() bool {
		t.Helper()

		text, _ := call("namespace_list", map[string]any{"datastore": testenv.Archive})

		return strings.Contains(text, ns)
	}

	if text, failed := call("namespace_create", map[string]any{"datastore": testenv.Archive, "namespace": ns}); !failed || !strings.Contains(text, "did not say yes") || there() {
		t.Fatalf("a change said no to = %q", text)
	}

	mu.Lock()
	say = "accept"
	mu.Unlock()
	if text, failed := call("namespace_create", map[string]any{"datastore": testenv.Archive, "namespace": ns}); failed || !there() {
		t.Fatalf("a change said yes to = %q", text)
	}
	if text, failed := call("namespace_delete", map[string]any{"datastore": testenv.Archive, "namespace": ns, "confirm": true}); failed || there() {
		t.Errorf("a delete said yes to = %q", text)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 3 || !strings.Contains(asked[2], "namespace_delete") || !strings.Contains(asked[2], ns) {
		t.Errorf("asked %q", asked)
	}
}

// The commands a person runs to check an install, rather than a client.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinarysCommandsForAPerson(t *testing.T) {
	live(t)

	run := func(t *testing.T, args ...string) string {
		t.Helper()

		out, _, err := binary.Run(t, "", serverEnv(t), args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}

		return out
	}

	if got := run(t, "version"); !strings.HasPrefix(got, "pbs-mcp ") {
		t.Errorf("version = %q", got)
	}
	// tools needs no server, and says what it would register
	if got := run(t, "tools", "-q", "--toolsets", "all", "--enable-write", "--enable-delete"); len(strings.Fields(got)) != len(suite.ToolNames(t)) {
		t.Errorf("tools -q listed %d tools, and the server registers %d", len(strings.Fields(got)), len(suite.ToolNames(t)))
	}
	if got := run(t, "info"); !strings.HasPrefix(got, "Proxmox Backup Server 4.2.") || !strings.HasSuffix(got, " at "+world.URL+"\n") {
		t.Errorf("info = %q", got)
	}
}
