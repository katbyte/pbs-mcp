//go:build acceptance

package tools_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/katbyte/pbs-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	// world is the server under test, nil when the environment names none and every test skips
	world *testenv.World
	// suite is the one client session every test calls the tools through, as the admin token with every tool registered, and the record of what was
	// called
	suite = &acctest.Suite{NotReady: testenv.NotConfigured}
)

// runSuite finds the server under test, makes sure it is the throwaway, runs the tests and holds the run to having called every tool and shown no
// secret, returning the code to exit with.
func runSuite(m *testing.M) int {
	if !testenv.Configured() {
		return m.Run()
	}

	ctx := context.Background()
	var err error
	if world, err = testenv.Open(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	if suite, err = served(ctx, world.Admin, tools.Options{Toolsets: []string{registry.All}, EnableWrite: true, EnableDelete: true}); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	suite.CannotAnswer = map[string]string{
		"tape_key_restore": "the test server's tape drive is a virtual one, which cannot encrypt, so no tape there holds a key to read back",
	}
	for _, token := range []string{world.AdminToken, world.ReadToken} {
		_, secret, _ := strings.Cut(token, ":")
		suite.Secret(secret)
		binary.Secrets = append(binary.Secrets, secret)
	}

	code := m.Run()
	binary.Remove()

	// every registered tool must have answered something above, not only refused it. Only a whole run can say that, so a -run or -skip filter skips
	// the check
	if acctest.WholeRun() {
		report, err := suite.CoverageReport()
		if err != nil {
			fmt.Fprintln(os.Stderr, "\n"+err.Error())
			code = 1
		}
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			code = 1
		}
	}
	if report := suite.LeakReport(); report != "" {
		fmt.Fprint(os.Stderr, report)
		code = 1
	}

	return code
}

// served is a client session to an MCP server registering the tools the options ask for with a client.
func served(ctx context.Context, c *pbs.Client, opts tools.Options) (*acctest.Suite, error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "pbs-mcp-acceptance", Version: "test"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	if _, err := tools.RegisterAll(srv, c, opts); err != nil {
		return nil, err
	}

	return acctest.Connect(ctx, srv)
}

// live skips a test when the environment names no server.
func live(t *testing.T) {
	t.Helper()

	if !suite.Ready {
		t.Skip(suite.NotReady)
	}
}

// asReader is a client session as the token that may only look, with every tool the options let in. Its calls are not counted towards the run's: a
// tool is covered by the admin token's session.
func asReader(t *testing.T, opts tools.Options) *acctest.Suite {
	t.Helper()

	live(t)
	opts.Toolsets = []string{registry.All}
	reader, err := served(t.Context(), world.Reader, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Session.Close() })

	return reader
}

// patience is how long a task the tests start may take: the server runs under emulation on a Mac, where a verify of a few backups takes a while.
const patience = 5 * time.Minute

// lostTrack is what a server under emulation says when it mistakes one of its own tasks for another process's: each of its threads reads a start
// time of its own where a native server reads one for the whole process. Asking again reaches another thread.
const lostTrack = "upid does not belong to this process"

// ended waits for a task to end and answers task_get's last word on it. Under emulation the server can also call a task it lost track of unknown
// while it runs, until its log has its last line, so unknown is waited past too.
func ended(t *testing.T, upid string) map[string]any {
	t.Helper()

	var last map[string]any
	var err error
	if !acctest.EventuallyWithin(patience, func() bool {
		last, err = suite.Invoke("task_get", map[string]any{"upid": upid})
		if err != nil {
			return !strings.Contains(err.Error(), lostTrack)
		}

		return last["status"] != "running" && last["status"] != "unknown"
	}) {
		t.Fatalf("the task %s had not ended after %s: %v", upid, patience, last)
	}
	if err != nil {
		t.Fatalf("task_get %s: %v", upid, err)
	}

	return last
}

// calm calls a tool that asks where a task stands, again while the server says it lost track of the task, and fails the test on any other error.
func calm(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()

	var out map[string]any
	var err error
	for range 10 {
		if out, err = suite.Invoke(tool, args); err == nil || !strings.Contains(err.Error(), lostTrack) {
			break
		}
	}
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}

	return out
}

// rows is a list tool's rows by a field of each, every page of it.
func rows(t *testing.T, s *acctest.Suite, tool string, args map[string]any, field, key string) map[string]map[string]any {
	t.Helper()

	out := map[string]map[string]any{}
	offset := 0
	for {
		page := map[string]any{"limit": 1000, "offset": offset}
		maps.Copy(page, args)
		answer := s.Call(t, tool, page)
		for _, row := range acctest.Rows(t, answer[field], field) {
			out[acctest.Str(row[key])] = row
		}
		next, more := answer["next_offset"]
		if !more || next == nil {
			return out
		}
		offset = acctest.NumOr0(next)
	}
}
