package tools

import (
	"context"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools end to end against the stand-in server: the calls a handler makes and the answer it makes of them, with no server. The live suite under
// acceptance/tools holds the same tools to a real one.

// everything is the options that register every tool: the ones that change something, and the ones that delete.
var everything = Options{EnableWrite: true, EnableDelete: true}

// session connects an in-memory MCP client to a server registering every tool against the stand-in, with the given options.
func session(t *testing.T, srv *pbstest.Server, opts Options) *acctest.Suite {
	t.Helper()

	m := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(m, srv.Client(), opts); err != nil {
		t.Fatal(err)
	}

	return connect(t, m)
}

// connect is a client session to a server, closed when the test ends.
func connect(t *testing.T, srv *mcp.Server) *acctest.Suite {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	suite, err := acctest.Connect(ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = suite.Session.Close() })

	return suite
}

// unreachable is a client for a server that is never called, for the tests of which tools are registered: nothing is sent until a call is made.
func unreachable(t *testing.T) *pbs.Client {
	t.Helper()

	c, err := pbs.Connect("127.0.0.1:1", pbstest.Token)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

// register is the names RegisterAll registers for the options.
func register(t *testing.T, opts Options) []string {
	t.Helper()

	names, err := RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()}), unreachable(t), opts)
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// refused is what RegisterAll refuses the options with.
func refused(t *testing.T, opts Options) string {
	t.Helper()

	_, err := RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()}), unreachable(t), opts)
	if err == nil {
		t.Errorf("%+v was accepted", opts)

		return ""
	}

	return err.Error()
}
