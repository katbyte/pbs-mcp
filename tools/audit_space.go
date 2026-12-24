package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The limits audit_space holds a server to unless told others.
const (
	defaultFullPercent = 80
	criticalPercent    = 95
	defaultFullDays    = 30
)

// spaceAudit looks at whether each datastore can take the next backup: how full it is and will be, and whether it can be written to at all.
type spaceAudit struct {
	fullPercent int
	fullDays    int
	now         time.Time
}

func (a spaceAudit) run(ctx context.Context, r *registry) (*findings, error) {
	stores, err := r.datastores(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{}
	for _, d := range stores {
		f.checked++
		switch {
		case d.MountStatus == "notmounted":
			f.add(notice, "datastore_not_mounted", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s is on a removable disk that is not plugged in, so nothing can be backed up to it or restored from it until it is", d.Name))
		case d.Maintenance == "offline":
			// its space cannot be read while it is offline, which the maintenance finding below says
		case d.Error != "":
			f.add(critical, "datastore_unreadable", "datastore", d.Name, d.Name, fmt.Sprintf("the space of the datastore %s cannot be read, so backups to it are likely to fail: %s", d.Name, d.Error))
		case d.UsedPercent >= criticalPercent:
			f.add(critical, "datastore_full", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s is %d%% full, %s left: backups to it fail once it is full, and a garbage collection needs room to run. Prune, then run gc_run", d.Name, d.UsedPercent, sized(d.AvailableBytes)))
		case d.UsedPercent >= a.fullPercent:
			f.add(warning, "datastore_full", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s is %d%% full, %s left", d.Name, d.UsedPercent, sized(d.AvailableBytes)))
		}

		if full, err := time.Parse(time.RFC3339, d.EstimatedFull); err == nil && full.Before(a.now.AddDate(0, 0, a.fullDays)) {
			f.add(warning, "datastore_filling", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s will be full around %s at the rate it has been filling", d.Name, d.EstimatedFull))
		}

		switch d.Maintenance {
		case "":
		case "offline":
			f.add(warning, "datastore_in_maintenance", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s is offline for maintenance, so nothing can be backed up to it or restored from it: %s", d.Name, orNothing(d.MaintenanceMessage, "no reason was given")))
		default:
			f.add(warning, "datastore_in_maintenance", "datastore", d.Name, d.Name, fmt.Sprintf("the datastore %s is %s for maintenance, so backups to it fail: %s", d.Name, d.Maintenance, orNothing(d.MaintenanceMessage, "no reason was given")))
		}
	}

	// the disk the server runs from: logs and task records stop being written when it is full. Seeing it needs Sys.Audit, which a token for
	// backups alone may not have
	status, err := client.Record(r.pbs.GetNodesByNodeStatus(ctx, node))
	switch {
	case client.IsForbidden(err):
	case err != nil:
		return nil, fmt.Errorf("reading the server's own disk: %w", err)
	case status.Root != nil && status.Root.Total > 0:
		f.checked++
		used := percent(status.Root.Used, status.Root.Total)
		switch {
		case used >= criticalPercent:
			f.add(critical, "server_disk_full", "server", node, "", fmt.Sprintf("the disk the server runs from is %d%% full, %s left: it stops recording tasks and may stop answering once it is full", used, sized(status.Root.Avail)))
		case used >= a.fullPercent:
			f.add(warning, "server_disk_full", "server", node, "", fmt.Sprintf("the disk the server runs from is %d%% full, %s left", used, sized(status.Root.Avail)))
		}
	}

	return f, nil
}

func registerSpaceAudit(r *registry) {
	type auditSpaceIn struct {
		FullPercent int `json:"full_percent,omitempty" jsonschema:"how full a datastore gets before it is a warning, in per cent; 80 unless given. 95 is always critical"`
		FullDays    int `json:"full_days,omitempty"    jsonschema:"how soon a datastore must be going to fill up to be a warning, in days; 30 unless given"`
		auditIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_space",
		Description: "Find the datastores that cannot take the next backup, or soon will not: one nearly full or filling up fast, one whose space cannot be read, one in maintenance, and a removable one not plugged in. Also the disk the server itself runs from.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditSpaceIn) (*mcp.CallToolResult, auditOut, error) {
		a := spaceAudit{fullPercent: in.FullPercent, fullDays: in.FullDays, now: time.Now()}
		if a.fullPercent <= 0 {
			a.fullPercent = defaultFullPercent
		}
		if a.fullDays <= 0 {
			a.fullDays = defaultFullDays
		}

		f, err := a.run(ctx, r)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, f.answer(in.PageIn), nil
	})
}
