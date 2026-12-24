//go:build acceptance

// The binary, not the package. Everything else in this suite drives tools.RegisterAll in process, which is every line of tool code the binary runs;
// what it never touches is the thin layer around it: stdio framing, the flags and environment reaching the server, the HTTP routes, and what a bad
// start says. Those break silently: a stray line on stdout corrupts the protocol and a client simply fails to connect, with every other test green.
//
// So this is a smoke test: the real binary, built from this checkout, spoken to the way a client speaks to it, against the same server.
package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	binOnce   sync.Once
	binPath   string
	binDir    string
	errBinary error
)

// removeBinary deletes the binary the smoke test built, at the end of the run: it is built once for the suite, so no one test can clean it up.
func removeBinary() {
	if binDir != "" {
		_ = os.RemoveAll(binDir)
	}
}

// builtBinary builds pbs-mcp from this checkout, once per run, so the test speaks to the code in the tree rather than to whatever is installed.
func builtBinary(t *testing.T) string {
	t.Helper()

	if !suite.Ready {
		t.Skip(suite.NotReady)
	}
	binOnce.Do(func() {
		// not t.TempDir: the binary is built once and outlives the test that built it
		binDir, errBinary = os.MkdirTemp("", "pbs-mcp-binary") //nolint:usetesting // removed by removeBinary at the end of the run
		if errBinary != nil {
			return
		}
		binPath = filepath.Join(binDir, "pbs-mcp")
		build := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, ".") //nolint:gosec // G204: go build, with the arguments the test wrote
		build.Dir = "../.."
		if out, err := build.CombinedOutput(); err != nil {
			errBinary = fmt.Errorf("building pbs-mcp: %w\n%s", err, out)
		}
	})
	if errBinary != nil {
		t.Fatal(errBinary)
	}

	return binPath
}

// bareEnv is an environment with nothing of ours in it: a stray PBS_* in the shell running the tests cannot change what is registered, and HOME is an
// empty directory, so a real ~/.pbs-mcp cannot either.
func bareEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, extra...)
}

// serverEnv is the environment a client would give the binary: the server under test, its fingerprint, and the admin token.
func serverEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return bareEnv(t, append([]string{"PBS_SERVER=" + world.URL, "PBS_TOKEN=" + world.AdminToken, "PBS_FINGERPRINT=" + world.Fingerprint}, extra...)...)
}

// secrets are what the binary must never write: both tokens' secrets.
func secrets() []string {
	out := make([]string, 0, 2)
	for _, token := range []string{world.AdminToken, world.ReadToken} {
		_, secret, _ := strings.Cut(token, ":")
		out = append(out, secret)
	}

	return out
}

// syncBuffer collects output a process writes while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// teeReadCloser is a reader that also closes the process's stdout.
type teeReadCloser struct {
	io.Reader
	io.Closer
}

// stdio starts "pbs-mcp serve" as a client does, connects an MCP session over its stdin and stdout, and keeps everything the process wrote to
// each stream so a test can read them. dir is the working directory, for the config file.
func stdio(t *testing.T, dir string, env []string, args ...string) (session *mcp.ClientSession, wrote, wroteErr *syncBuffer) {
	t.Helper()

	ctx := context.WithoutCancel(t.Context())
	cmd := exec.CommandContext(ctx, builtBinary(t), append([]string{"serve"}, args...)...) //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
	cmd.Env = env
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := &syncBuffer{}, &syncBuffer{}
	cmd.Stderr = errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	session, err = mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(ctx, &mcp.IOTransport{Reader: teeReadCloser{Reader: io.TeeReader(stdout, out), Closer: stdout}, Writer: stdin}, nil)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("connecting to the binary over stdio: %v\nstderr: %s", err, errOut)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	return session, out, errOut
}

// toolNamesOf lists the tools a session's server registered.
func toolNamesOf(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()

	res, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	listed := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		listed = append(listed, tool.Name)
	}
	slices.Sort(listed)

	return listed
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
	session, out, errOut := stdio(t, t.TempDir(), serverEnv(t, "PBS_LOG=TRACE"), "--toolsets", "all")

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
	// the logging that must not be on stdout does happen, on stderr: the version it started as first, the start, and the traffic at trace, with no
	// secret in it
	logged := errOut.String()
	if !strings.Contains(logged, "registered") || !strings.Contains(logged, "/api2/json/version") {
		t.Errorf("stderr has no start line and no traffic at trace level: %q", logged)
	}
	if first, _, _ := strings.Cut(logged, "\n"); !strings.Contains(first, `msg="pbs-mcp `) || !strings.HasSuffix(first, ` starting"`) {
		t.Errorf("stderr does not open with the version the binary started as: %q", first)
	}
	for _, secret := range secrets() {
		if strings.Contains(logged, secret) || strings.Contains(out.String(), secret) {
			t.Error("a token's secret is in what the binary wrote")
		}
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
			// an empty working directory: only the flags and the environment under test decide what is registered
			session, _, _ := stdio(t, t.TempDir(), serverEnv(t, c.env...), c.args...)
			slices.Sort(c.want)
			if listed := toolNamesOf(t, session); !slices.Equal(listed, c.want) {
				t.Errorf("registered %v, want %v", listed, c.want)
			}
		})
	}
}

// A .pbs-mcp in the working directory is how a project configures the binary without putting a token in .mcp.json. A setting of two words is
// spelled there as the environment spells it.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryReadsTheConfigFileInTheWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	config := "SERVER=" + world.URL + "\nTOKEN=" + world.AdminToken + "\nPBS_FINGERPRINT=" + world.Fingerprint + "\nTOOLSETS=remote\n"
	if err := os.WriteFile(filepath.Join(dir, ".pbs-mcp"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	// nothing in the environment: the file is all it has
	session, _, _ := stdio(t, dir, bareEnv(t))
	if listed := toolNamesOf(t, session); !slices.Contains(listed, "remote_list") || len(listed) != len(core)+2 {
		t.Errorf("the toolset in the config file was not used: %v", listed)
	}
	if !reachedThrough(t, session) {
		t.Error("the address, the fingerprint and the token in the config file did not reach the client")
	}
}

// --listen has to serve the protocol at /mcp behind the bearer check, answer the health probe a container watches, stay up, and shut down when asked.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryServesHTTP(t *testing.T) {
	const token = "zzyzx-binary-token" //nolint:gosec // G101: a made-up value for the throwaway server, which is no credential of anything real

	ctx := context.WithoutCancel(t.Context())
	addr := freePort(t)
	cmd := exec.CommandContext(ctx, builtBinary(t), "serve", "--listen", addr, "--auth-token", token, "--toolsets", "all") //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
	cmd.Env = serverEnv(t)
	errOut := &syncBuffer{}
	cmd.Stderr, cmd.Stdout = errOut, errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	base := "http://" + addr
	waitHealthy(t, base, exited, errOut)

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
		session, err = mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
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
		asked := time.Now()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-exited:
			if err != nil {
				t.Errorf("exit after SIGTERM: %v\n%s", err, errOut)
			}
			// a container gets ten seconds to stop before it is killed
			if took := time.Since(asked); took > 5*time.Second {
				t.Errorf("took %s to stop with a client connected", took.Round(time.Millisecond))
			}
		case <-time.After(shutdownGrace):
			t.Errorf("still running %s after SIGTERM", shutdownGrace)
		}
	})
}

// shutdownGrace is how long the binary gets to drain and exit.
const shutdownGrace = 15 * time.Second

// bearer adds the HTTP endpoint's token to every request.
func bearer(token string) http.RoundTripper {
	return roundTripper(func(r *http.Request) (*http.Response, error) {
		r.Header.Set("Authorization", "Bearer "+token)

		return http.DefaultTransport.RoundTrip(r)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// freePort is an address nothing is listening on, for --listen.
func freePort(t *testing.T) string {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	return l.Addr().String()
}

// waitHealthy polls the health probe until the server answers it, failing with whatever the process said if it exits first.
func waitHealthy(t *testing.T, base string, exited <-chan error, out *syncBuffer) {
	t.Helper()

	for range 100 {
		select {
		case err := <-exited:
			t.Fatalf("the server exited before serving: %v\n%s", err, out)
		default:
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/healthz", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := http.DefaultClient.Do(req); err == nil {
			body, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == "ok" {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no health response from the server\n%s", out)
}

// A start that cannot work has to say so and stop. A client waiting on stdio sees nothing at all otherwise, and a container restarts in a loop.
//
//nolint:paralleltest // each starts the binary, and they share one server
func TestTheBinaryRefusesAStartItCannotMake(t *testing.T) {
	for _, c := range []struct {
		name string
		env  []string
		args []string
		says string
	}{
		{name: "no server", env: bareEnv(t), says: "server parameter can't be empty"},
		{name: "no token", env: bareEnv(t, "PBS_SERVER="+world.URL), says: "token parameter can't be empty"},
		{name: "a token without its secret", env: bareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+testenv.Admin), says: "secret"},
		{name: "a fingerprint that is not one", env: bareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+world.AdminToken, "PBS_FINGERPRINT=zzyzx"), says: "fingerprint"},
		{name: "--listen with no auth token", args: []string{"--listen", "127.0.0.1:0"}, says: "--auth-token"},
		{name: "a toolset that does not exist", args: []string{"--toolsets", "zzyzx"}, says: "zzyzx"},
		{name: "an allow pattern matching nothing", args: []string{"--allow-tools", "zzyzx_*"}, says: "zzyzx_*"},
		{name: "deleting with no leave to change", args: []string{"--enable-delete"}, says: "--enable-delete needs --enable-write"},
		{name: "reading only and changing at once", args: []string{"--read-only", "--enable-write"}, says: "contradict each other"},
		{name: "reading only and asking to change at once", args: []string{"--read-only", "--ask"}, says: "--read-only and --ask contradict"},
		{name: "asking with nothing to ask about", args: []string{"--ask"}, says: "--ask needs --enable-write"},
		{name: "a flag there is none of", args: []string{"--zzyzx"}, says: "zzyzx"},
	} {
		t.Run(c.name, func(t *testing.T) { //nolint:paralleltest // as the test
			env := c.env
			if env == nil {
				env = serverEnv(t)
			}
			cmd := exec.CommandContext(context.WithoutCancel(t.Context()), builtBinary(t), append([]string{"serve"}, c.args...)...) //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
			cmd.Env = env
			cmd.Dir = t.TempDir() // no .pbs-mcp to fall back on
			out := &syncBuffer{}
			cmd.Stdout, cmd.Stderr = out, out

			done := make(chan error, 1)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			go func() { done <- cmd.Wait() }()

			select {
			case err := <-done:
				if err == nil {
					t.Errorf("exited 0, want a refusal: %s", out)
				}
			case <-time.After(shutdownGrace):
				_ = cmd.Process.Kill()
				t.Fatalf("still running: a bad start has to fail, not hang\n%s", out)
			}
			if got := out.String(); !strings.Contains(got, c.says) {
				t.Errorf("said %q, want it to name %q", got, c.says)
			}
			for _, secret := range secrets() {
				if strings.Contains(out.String(), secret) {
					t.Error("the refusal repeats a token's secret")
				}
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

	session, out, errOut := stdio(t, t.TempDir(), bareEnv(t, "PBS_SERVER="+world.URL, "PBS_TOKEN="+testenv.Admin+":"+wrong, "PBS_FINGERPRINT="+world.Fingerprint))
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

	session, _, _ := stdio(t, t.TempDir(), serverEnv(t), "--enable-write", "--enable-delete", "--ask", "--allow-tools", "namespace_*")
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

	addr := freePort(t)
	cmd := exec.CommandContext(ctx, builtBinary(t), "serve", "--listen", addr, "--auth-token", token, "--enable-write", "--enable-delete", "--ask", "--allow-tools", "namespace_*") //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
	cmd.Env = serverEnv(t)
	errOut := &syncBuffer{}
	cmd.Stderr, cmd.Stdout = errOut, errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	waitHealthy(t, "http://"+addr, exited, errOut)

	// the user answers what say holds, and every question is kept
	var mu sync.Mutex
	say, asked := "decline", []string{}
	answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		mu.Lock()
		defer mu.Unlock()

		asked = append(asked, req.Params.Message)

		return &mcp.ElicitResult{Action: say}, nil
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: answer}).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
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
	run := func(t *testing.T, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(context.WithoutCancel(t.Context()), builtBinary(t), args...) //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
		cmd.Env = serverEnv(t)
		cmd.Dir = t.TempDir()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}

		return string(out)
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
