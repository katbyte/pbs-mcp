package tools

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerServerTools(r *registry) {
	// serverInfoOut names this binary's build beside the server's version, because an MCP client keeps the binary it started with, and that is the one
	// that goes stale unnoticed.
	type serverInfoOut struct {
		PBSMCPVersion   string              `json:"pbs_mcp_version"             jsonschema:"the build of this MCP server answering, e.g. v0.1.0+4@g8909c7c: the tag, the commits since it, and the commit"`
		Address         string              `json:"address"                     jsonschema:"the address the server is asked at"`
		Version         string              `json:"version"                     jsonschema:"the Proxmox Backup Server version it runs, e.g. 4.2.16"`
		Fingerprint     string              `json:"fingerprint,omitempty"       jsonschema:"the SHA-256 fingerprint of its certificate, which a Proxmox VE storage and this server's --fingerprint take"`
		Kernel          string              `json:"kernel,omitempty"            jsonschema:"the kernel it runs"`
		CPU             string              `json:"cpu,omitempty"               jsonschema:"the processor's model"`
		CPUs            int                 `json:"cpus,omitempty"              jsonschema:"how many processor threads it has"`
		MemoryBytes     int                 `json:"memory_bytes,omitempty"      jsonschema:"how much memory it has, in bytes"`
		MemoryUsedBytes int                 `json:"memory_used_bytes,omitempty" jsonschema:"how much of that is in use"`
		RootBytes       int                 `json:"root_bytes,omitempty"        jsonschema:"the size of the disk the server itself runs from, not its datastores"`
		RootUsedBytes   int                 `json:"root_used_bytes,omitempty"   jsonschema:"how much of that is in use"`
		Booted          string              `json:"booted,omitempty"            jsonschema:"when the server last started, in RFC 3339"`
		UptimeSeconds   int                 `json:"uptime_seconds,omitempty"    jsonschema:"how long it has been running since, in seconds"`
		Subscription    string              `json:"subscription,omitempty"      jsonschema:"the state of its Proxmox subscription: active, notfound for none, expired, invalid"`
		Privileges      map[string][]string `json:"privileges"                  jsonschema:"what the API token may do, by path: Datastore.Audit to see backups, Datastore.Modify, Prune and Verify to change them, Sys.Audit to see the server's own state, Remote.Audit to see copies from other servers"`
		Note            string              `json:"note,omitempty"              jsonschema:"what a caller should know before going further, when there is something"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_info",
		Description: "Check the server answers and say what it is: its Proxmox Backup Server version, its certificate's fingerprint, its hardware, how long it has been up, and what the API token may do. Also names this MCP server's own build. A server that cannot be reached, or that refuses the token, is an error that says which. Start here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, serverInfoOut, error) {
		out := serverInfoOut{PBSMCPVersion: version.Version, Address: r.pbs.Client.BaseURL}

		v, err := client.Record(r.pbs.GetVersion(ctx))
		if err != nil {
			return nil, out, fmt.Errorf("the server at %s could not be asked its version: %w", out.Address, err)
		}
		out.Version = v.Version + "." + v.Release

		permissions, err := r.pbs.GetAccessPermissions(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the server at %s answers, and would not say what the token may do: %w", out.Address, err)
		}
		out.Privileges = privileges(permissions.Answer)

		var notes []string
		status, err := client.Record(r.pbs.GetNodesByNodeStatus(ctx, node))
		switch {
		case client.IsForbidden(err):
			notes = append(notes, "the token may not see the server's own state, so only its version is given: Sys.Audit on /system shows the rest")
		case err != nil:
			return nil, out, fmt.Errorf("the server at %s answers, and would not describe itself: %w", out.Address, err)
		default:
			out.Kernel, out.UptimeSeconds = status.Kversion, status.Uptime
			out.Booted = when(time.Now().Add(-time.Duration(status.Uptime) * time.Second).Truncate(time.Second))
			if status.Info != nil {
				out.Fingerprint = strings.ToUpper(status.Info.Fingerprint)
			}
			if status.Cpuinfo != nil {
				out.CPU, out.CPUs = status.Cpuinfo.Model, status.Cpuinfo.Cpus
			}
			if status.Memory != nil {
				out.MemoryBytes, out.MemoryUsedBytes = status.Memory.Total, status.Memory.Used
			}
			if status.Root != nil {
				out.RootBytes, out.RootUsedBytes = status.Root.Total, status.Root.Used
			}
		}

		if sub, err := client.Record(r.pbs.GetNodesByNodeSubscription(ctx, node)); err == nil {
			out.Subscription = sub.Status
		}

		switch {
		case !mayAnywhere(out.Privileges, "Datastore.Audit"):
			notes = append(notes, "the token may not see any datastore, so every list of backups and jobs is empty: give it, and its user, the Audit role on /datastore")
		case r.opts.EnableWrite && !mayAnywhere(out.Privileges, "Datastore.Modify") && !mayAnywhere(out.Privileges, "Datastore.Prune") && !mayAnywhere(out.Privileges, "Datastore.Verify"):
			notes = append(notes, "the token may only look: the tools that change something are registered, and the server will refuse them")
		}
		if !mayAnywhere(out.Privileges, "Remote.Audit") {
			notes = append(notes, "the token may not see the other servers backups are copied from, so the jobs that copy from them are left out of sync_job_list: Remote.Audit on /remote shows them")
		}
		out.Note = strings.Join(notes, "; ")

		return nil, out, nil
	})
}

// privileges are what a token may do by path, the privileges it holds at each, sorted.
func privileges(held map[string]map[string]bool) map[string][]string {
	out := map[string][]string{}
	for path, privs := range held {
		var names []string
		for _, name := range slices.Sorted(maps.Keys(privs)) {
			if privs[name] {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			out[path] = names
		}
	}

	return out
}

// mayAnywhere says whether the token holds a privilege on some path.
func mayAnywhere(privs map[string][]string, privilege string) bool {
	for _, names := range privs {
		if slices.Contains(names, privilege) {
			return true
		}
	}

	return false
}
