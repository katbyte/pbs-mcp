// Package main implements pbs-mcp, an MCP server and CLI for looking after a Proxmox Backup Server.
package main

import (
	"os"

	"github.com/gookit/color"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/pbs-mcp/cli"
)

func main() {
	if err := cli.Make().Execute(); err != nil {
		clog.Log.Error(color.Sprintf("<red>pbs-mcp:</> %v", err))

		os.Exit(1)
	}

	os.Exit(0)
}
