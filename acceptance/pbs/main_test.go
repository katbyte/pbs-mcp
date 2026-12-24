//go:build acceptance

// Package pbs_test runs the client in sdk/pbs against a throwaway Proxmox Backup Server in Docker. It tests one thing: that every request the client
// builds is one a real server takes, and that what the server answers decodes into the client's types without losing what it carries. The generated
// tests hold the client against its definitions; this holds it against the server, which the description behind those definitions only describes.
// Nothing here is about the tools; ../tools covers those.
//
// The suite refuses to run on any server but the one .scripts/testenv.sh started for it.
//
//	make testacc-sdk                        # a server started and torn down
//
//	eval "$(.scripts/testenv.sh up)"         # or drive it by hand
//	go test -tags acceptance ./acceptance/pbs/...
//	.scripts/testenv.sh down
package pbs_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// world is the server under test, nil when the environment names none and every test skips.
var world *testenv.World

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }

// runSuite finds the server under test, makes sure it is the throwaway, and runs the tests, returning the code to exit with.
func runSuite(m *testing.M) int {
	if !testenv.Configured() {
		return m.Run()
	}

	var err error
	if world, err = testenv.Open(context.Background(), client.WithCalls(&calls)); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	code := m.Run()

	// every call must have been made by something above, or be named in notCalled. Only a whole run can say that
	if !acctest.WholeRun() {
		return code
	}
	problems, total, err := uncovered()
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "\ncall coverage:", err)
		code = 1
	case len(problems) > 0:
		fmt.Fprintf(os.Stderr, "\ncall coverage: %d to put right, in the tests or in notCalled:\n", len(problems))
		for _, problem := range problems {
			fmt.Fprintln(os.Stderr, "  "+problem)
		}
		code = 1
	default:
		fmt.Fprintf(os.Stderr, "\ncall coverage: %d of %d calls made; the other %d are in notCalled\n", total-len(notCalled), total, len(notCalled))
	}

	return code
}

// admin is the client with the token that may do everything. It skips the test when the environment names no server.
func admin(t *testing.T) *pbs.Client {
	t.Helper()

	if world == nil {
		t.Skip(testenv.NotConfigured)
	}

	return world.Admin
}

// reader is the client with the token that may only look.
func reader(t *testing.T) *pbs.Client {
	t.Helper()

	if world == nil {
		t.Skip(testenv.NotConfigured)
	}

	return world.Reader
}
