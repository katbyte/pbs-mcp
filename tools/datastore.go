package tools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// datastore is one datastore as the tools give it: where backups are kept, how full it is, and whether it can be used.
type datastore struct {
	Name               string `json:"name"                          jsonschema:"the datastore's name, which every tool about its backups and jobs takes"`
	Comment            string `json:"comment,omitempty"             jsonschema:"what it is for, as whoever made it wrote"`
	BackendType        string `json:"backend_type,omitempty"        jsonschema:"where it keeps its data: filesystem, or s3 for an object store"`
	MountStatus        string `json:"mount_status,omitempty"        jsonschema:"for a datastore on a removable disk: mounted, notmounted; nonremovable otherwise"`
	Maintenance        string `json:"maintenance,omitempty"         jsonschema:"read-only or offline while it is in maintenance, when backups to it fail and, offline, nothing can be read either; absent when it is in use"`
	MaintenanceMessage string `json:"maintenance_message,omitempty" jsonschema:"why, as whoever put it in maintenance wrote"`
	TotalBytes         int    `json:"total_bytes"                   jsonschema:"the size of the disk it is on, in bytes"`
	UsedBytes          int    `json:"used_bytes"                    jsonschema:"how much of that is in use, in bytes"`
	AvailableBytes     int    `json:"available_bytes"               jsonschema:"how much is left, in bytes"`
	UsedPercent        int    `json:"used_percent"                  jsonschema:"how much of the disk is in use, in hundredths"`
	EstimatedFull      string `json:"estimated_full,omitempty"      jsonschema:"when it will be full at the rate it has been filling, in RFC 3339; absent when it is not filling"`
	Error              string `json:"error,omitempty"               jsonschema:"why its space could not be read, as the server says: it is not mounted, or offline"`
}

// datastores are every datastore the token may see, with how full each is, by name.
func (r *registry) datastores(ctx context.Context) ([]datastore, error) {
	listed, err := r.pbs.GetAdminDatastore(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the datastores: %w", err)
	}
	usage, err := r.pbs.GetStatusDatastoreUsage(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading how full the datastores are: %w", err)
	}
	used := map[string]pbs.GetStatusDatastoreUsageAnswer{}
	for _, u := range usage.Answer {
		used[u.Store] = u
	}

	now := time.Now()
	out := make([]datastore, 0, len(listed.Answer))
	for _, s := range listed.Answer {
		d := datastore{Name: s.Store, Comment: s.Comment, BackendType: s.BackendType, MountStatus: s.MountStatus}
		d.Maintenance, d.MaintenanceMessage = maintenance(s.Maintenance)
		if u, ok := used[s.Store]; ok {
			d.Error = u.Error
			// an unreadable datastore says so with error, and an avail of -1
			if u.Error == "" && u.Avail >= 0 {
				d.TotalBytes, d.UsedBytes, d.AvailableBytes, d.UsedPercent = u.Total, u.Used, u.Avail, percent(u.Used, u.Total)
			}
			// a date that has passed is the server's way of saying it is not filling
			if full := time.Unix(int64(u.EstimatedFullDate), 0); u.EstimatedFullDate > 0 && full.After(now) {
				d.EstimatedFull = when(full)
			}
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b datastore) int { return cmp.Compare(a.Name, b.Name) })

	return out, nil
}

func registerDatastoreTools(r *registry) {
	type datastoreListOut struct {
		Datastores []datastore `json:"datastores"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "datastore_list",
		Description: "List the datastores, where backups are kept: how full each is and when it will be full at the rate it fills, whether it is in maintenance, and why its space cannot be read when it cannot. Each datastore's name is what the tools about its backups and jobs take.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, datastoreListOut, error) {
		all, err := r.datastores(ctx)
		if err != nil {
			return nil, datastoreListOut{}, err
		}

		out := datastoreListOut{}
		out.Datastores, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})
}
