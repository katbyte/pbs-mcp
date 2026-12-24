package tools

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// jobAudit looks at what the server does on a schedule to keep backups whole and their space in hand: whether each datastore has it, and how its
// last run went.
type jobAudit struct{}

func (jobAudit) run(ctx context.Context, r *registry) (*findings, error) {
	stores, err := r.datastores(ctx)
	if err != nil {
		return nil, err
	}
	gcs, err := r.gcJobs(ctx)
	if err != nil {
		return nil, err
	}
	verifies, err := r.verifyJobs(ctx)
	if err != nil {
		return nil, err
	}
	prunes, err := r.pruneJobs(ctx)
	if err != nil {
		return nil, err
	}
	syncs, err := r.syncJobs(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{}
	for _, g := range gcs {
		f.checked++
		if g.Schedule == "" {
			f.add(warning, "gc_unscheduled", "datastore", g.Datastore, g.Datastore, fmt.Sprintf("the datastore %s has no garbage collection scheduled, so the space of backups pruned or removed is never freed unless gc_run is asked", g.Datastore))
		}
		if severity := outcome(g.LastRunStatus, warning); severity != "" {
			f.add(severity, "gc_failed", "datastore", g.Datastore, g.Datastore, fmt.Sprintf("the last garbage collection of %s %s; task_log with %s says why", g.Datastore, endedHow(g.LastRunStatus), g.LastRunUPID))
		}
		if g.StillBad > 0 {
			f.add(critical, "damaged_data_in_use", "datastore", g.Datastore, g.Datastore, fmt.Sprintf("the datastore %s holds %d pieces of data a verify found damaged that backups still use: those backups cannot be restored whole. A new backup of each guest replaces them", g.Datastore, g.StillBad))
		}
	}

	for _, j := range verifies {
		f.checked++
		ran(f, "verify", j.ID, j.Datastore, j.lastRun, critical, "some backup it read is damaged")
	}
	for _, j := range prunes {
		f.checked++
		if j.Disabled {
			f.add(notice, "prune_off", "job", j.ID, j.Datastore, fmt.Sprintf("the prune job %s is switched off, so the backups in %s pile up", j.ID, reach(j.Datastore, j.Namespace, j.MaxDepth)))
		}
		if !j.Keep.any() {
			f.add(notice, "prune_keeps_all", "job", j.ID, j.Datastore, fmt.Sprintf("the prune job %s has no rules, so it keeps every backup", j.ID))
		}
		ran(f, "prune", j.ID, j.Datastore, j.lastRun, warning, "old backups pile up until it runs")
	}
	for _, j := range syncs {
		f.checked++
		copied := j.other()
		if j.Direction == pull {
			copied = inNamespace(j.Datastore, j.Namespace)
		}
		ran(f, "sync", j.ID, j.Datastore, j.lastRun, warning, "the copy in "+copied+" is out of date")
	}

	// a datastore with backups no verify reaches is never checked: a disk that loses data in it says nothing until a restore fails
	for _, d := range stores {
		if d.Maintenance == "offline" || d.MountStatus == "notmounted" {
			continue
		}
		if !slices.ContainsFunc(verifies, func(j verifyJob) bool {
			return j.Datastore == d.Name && j.Namespace == "" && j.MaxDepth == nil && j.Schedule != ""
		}) {
			f.add(warning, "datastore_unverified", "datastore", d.Name, d.Name, fmt.Sprintf("no verify job checks all of the datastore %s on a schedule, so a backup in it that a failing disk damaged is found only when it is restored", d.Name))
		}
		if !slices.ContainsFunc(prunes, func(j pruneJob) bool { return j.Datastore == d.Name && !j.Disabled }) {
			f.add(notice, "datastore_unpruned", "datastore", d.Name, d.Name, fmt.Sprintf("no prune job runs on the datastore %s, so its backups pile up unless what makes them prunes them, as a Proxmox VE backup job can", d.Name))
		}
	}

	return f, nil
}

// ran notes how a job's last run went, and a scheduled job that has none.
func ran(f *findings, kind, id, store string, last lastRun, failed, meaning string) {
	if last.Schedule == "" {
		f.add(notice, kind+"_unscheduled", "job", id, store, fmt.Sprintf("the %s job %s has no schedule, so it runs only when asked", kind, id))
	}
	if severity := outcome(last.LastRunStatus, failed); severity != "" {
		detail := fmt.Sprintf("the last run of the %s job %s %s", kind, id, endedHow(last.LastRunStatus))
		if severity == failed {
			detail += ": " + meaning
		}
		f.add(severity, kind+"_failed", "job", id, store, detail+"; task_log with "+last.LastRunUPID+" says why")
	}
}

func registerJobAudit(r *registry) {
	add(r, readTool, &mcp.Tool{
		Name:        "audit_jobs",
		Description: "Find what the server does on a schedule that is not getting done: a garbage collection, verify, prune or sync job whose last run failed or was lost, damaged data backups still use, a datastore no verify job checks or no prune job keeps in hand, and jobs switched off or with no schedule.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
		f, err := jobAudit{}.run(ctx, r)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, f.answer(in.PageIn), nil
	})
}
