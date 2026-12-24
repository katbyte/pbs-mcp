//go:build acceptance

// Package tools_test runs every MCP tool against a real Proxmox Backup Server: the throwaway one .scripts/testenv.sh starts in Docker, filled by
// testpbs/furnish.sh with datastores, backups good and damaged, jobs that work and ones that fail. The run fails when a registered tool was never seen
// to answer, and when a tool says a token's secret.
//
// The suite refuses to run on any server but the one .scripts/testenv.sh started for it.
//
//	make testacc-tools                        # a server started, tested and torn down
//
//	eval "$(.scripts/testenv.sh up)"           # or drive it by hand
//	go test -tags acceptance ./acceptance/tools/...
//	.scripts/testenv.sh down
package tools_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }
