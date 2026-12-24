package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// defaultStaleDays is how old a group's newest backup may be before audit_backups says so, unless told otherwise.
const defaultStaleDays = 7

// backupAudit looks at every backup group the token may see, in every namespace, for one that has stopped getting backups and backups a verify found
// damaged.
type backupAudit struct {
	staleDays int
	now       time.Time
}

func (a backupAudit) run(ctx context.Context, r *registry) (*findings, error) {
	stores, err := r.datastores(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{}
	for _, d := range stores {
		if d.Maintenance == "offline" || d.MountStatus == "notmounted" {
			continue
		}
		spaces, err := r.namespaces(ctx, d.Name)
		if err != nil {
			f.add(warning, "datastore_unreadable", "datastore", d.Name, d.Name, fmt.Sprintf("the backups in %s could not be listed: %v", d.Name, err))

			continue
		}

		for _, ns := range append([]namespace{{}}, spaces...) {
			where := whereIn{Datastore: d.Name, Namespace: ns.Namespace}
			all, err := r.snapshots(ctx, where, groupIn{})
			if err != nil {
				f.add(warning, "datastore_unreadable", "datastore", d.Name, d.Name, fmt.Sprintf("the backups in %s could not be listed: %v", inNamespace(d.Name, ns.Namespace), err))

				continue
			}
			a.groups(f, where, all)
		}
	}

	return f, nil
}

// groups notes what is wrong with each group in one place, from its backups, newest first.
func (a backupAudit) groups(f *findings, where whereIn, all []snapshot) {
	newest := map[string]bool{}
	for _, s := range all {
		name := group(s.BackupType, s.BackupID)
		first := !newest[name]
		newest[name] = true
		if first {
			f.checked++
		}

		note := func(severity, check, kind, detail string) {
			f.all = append(f.all, auditFinding{Severity: severity, Check: check, Kind: kind, Name: name, Datastore: where.Datastore, Namespace: where.Namespace, Detail: detail})
		}
		taken, _ := time.Parse(time.RFC3339, s.BackupTime)
		switch {
		case first && s.Verified == "failed":
			note(critical, "newest_backup_damaged", "backup", fmt.Sprintf("the newest backup of %s in %s, taken %s, was found damaged by a verify, so it cannot be restored whole: the next backup of it replaces the damaged data", name, inNamespace(where.Datastore, where.Namespace), s.BackupTime))
		case s.Verified == "failed":
			note(warning, "backup_damaged", "backup", fmt.Sprintf("the backup of %s in %s taken %s was found damaged by a verify, so it cannot be restored whole", name, inNamespace(where.Datastore, where.Namespace), s.BackupTime))
		}
		if first && !taken.IsZero() && a.now.Sub(taken) > time.Duration(a.staleDays)*24*time.Hour {
			note(warning, "backup_stale", "group", fmt.Sprintf("the newest backup of %s in %s was taken %s, %d days ago: its backups have stopped, or it is gone and its backups are left over", name, inNamespace(where.Datastore, where.Namespace), s.BackupTime, int(a.now.Sub(taken).Hours()/24)))
		}
	}
}

func registerBackupAudit(r *registry) {
	type auditBackupsIn struct {
		StaleDays int `json:"stale_days,omitempty" jsonschema:"how old a group's newest backup may be before it is a warning, in days; 7 unless given"`
		auditIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_backups",
		Description: "Find the backups that would let a restore down: backups a verify found damaged, the gravest when it is a group's newest, and groups whose newest backup is old, whose backups have stopped. Looks in every datastore and namespace the token may see.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditBackupsIn) (*mcp.CallToolResult, auditOut, error) {
		a := backupAudit{staleDays: in.StaleDays, now: time.Now()}
		if a.staleDays <= 0 {
			a.staleDays = defaultStaleDays
		}

		f, err := a.run(ctx, r)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, f.answer(in.PageIn), nil
	})
}
