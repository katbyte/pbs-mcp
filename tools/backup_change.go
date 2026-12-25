package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// snapshotIn names one backup: its group and when it was taken, where it is.
type snapshotIn struct {
	BackupType string `json:"backup_type" jsonschema:"the kind of guest: vm, ct or host"`
	BackupID   string `json:"backup_id"   jsonschema:"the guest's number, or the host's name"`
	BackupTime string `json:"backup_time" jsonschema:"when it was taken, in RFC 3339, as backup_snapshot_list gives it"`
	whereIn
}

// checked is when the backup was taken, as the server takes it, refused with the reason when a part of its name is missing or wrong.
func (in snapshotIn) checked() (int64, error) {
	var missing []error
	for _, part := range []struct{ name, value string }{{"backup_type", in.BackupType}, {"backup_id", in.BackupID}, {"backup_time", in.BackupTime}} {
		if part.value == "" {
			missing = append(missing, fmt.Errorf("%s is required: a backup is named by its backup_type, backup_id and backup_time, as backup_snapshot_list gives them", part.name))
		}
	}
	if err := errors.Join(append(missing, in.whereIn.checked(), groupIn{BackupType: in.BackupType}.checked())...); err != nil {
		return 0, err
	}

	return parseTime("backup_time", in.BackupTime)
}

// String is the backup as a sentence names it: vm/100 taken 2026-12-22T06:50:21Z in backups, namespace lab.
func (in snapshotIn) String() string {
	return fmt.Sprintf("%s taken %s in %s", group(in.BackupType, in.BackupID), in.BackupTime, inNamespace(in.Datastore, in.Namespace))
}

// errNoSnapshot is a backup named that there is not.
var errNoSnapshot = errors.New("there is no such backup")

// snapshotThere is the backup in, and every backup of its group, refused when the server has no such backup.
func (r *registry) snapshotThere(ctx context.Context, in snapshotIn, taken int64) (backup snapshot, backups []snapshot, err error) {
	backups, err = r.snapshots(ctx, in.whereIn, groupIn{BackupType: in.BackupType, BackupID: in.BackupID})
	if err != nil {
		return snapshot{}, nil, err
	}

	at := unix(taken)
	i := slices.IndexFunc(backups, func(s snapshot) bool { return s.BackupTime == at })
	if i < 0 {
		return snapshot{}, backups, fmt.Errorf("%w: %s; backup_snapshot_list names the ones there are", errNoSnapshot, in)
	}

	return backups[i], backups, nil
}

func registerBackupChanges(r *registry) {
	type backupSnapshotProtectIn struct {
		snapshotIn
		Protected bool `json:"protected"         jsonschema:"true to protect it, false to let the next prune remove it as its rules say"`
		DryRun    bool `json:"dry_run,omitempty" jsonschema:"say what would change and change nothing"`
	}
	type backupSnapshotChangeOut struct {
		Backup snapshot `json:"backup" jsonschema:"the backup, as it is after the change"`
		changed
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "backup_snapshot_protect",
		Description: "Protect a backup, so that no prune removes it and it cannot be removed until it is unprotected: one to keep past its group's rules, such as the last before a change. Or unprotect it, so the next prune removes it if its rules no longer keep it. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupSnapshotProtectIn) (*mcp.CallToolResult, backupSnapshotChangeOut, error) {
		taken, err := in.checked()
		if err != nil {
			return nil, backupSnapshotChangeOut{}, err
		}
		s, _, err := r.snapshotThere(ctx, in.snapshotIn, taken)
		if err != nil {
			return nil, backupSnapshotChangeOut{}, err
		}

		out := backupSnapshotChangeOut{Backup: s, Changes: []string{}, DryRun: in.DryRun}
		switch {
		case s.Protected == in.Protected:
			out.noted("nothing needed changing: it is already as asked")

			return nil, out, nil
		case in.Protected:
			out.did("would protect %s", "protected %s", in.snapshotIn)
		default:
			out.did("would unprotect %s: the next prune removes it if its rules no longer keep it", "unprotected %s: the next prune removes it if its rules no longer keep it", in.snapshotIn)
		}
		if in.DryRun {
			return nil, out, nil
		}

		if _, err := r.pbs.PutAdminDatastoreByStoreProtected(ctx, in.Datastore, pbs.PutAdminDatastoreByStoreProtectedRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: taken, Protected: in.Protected}); err != nil {
			return nil, backupSnapshotChangeOut{}, fmt.Errorf("%s was not changed: %w", in.snapshotIn, err)
		}
		if out.Backup, _, err = r.snapshotThere(ctx, in.snapshotIn, taken); err != nil {
			out.Backup.Protected = in.Protected
			out.noted("it was changed, and could not be read back: %v", err)
		}

		return nil, out, nil
	})

	type backupSnapshotDeleteIn struct {
		snapshotIn
		Confirm bool `json:"confirm,omitempty" jsonschema:"remove it: without this the answer says what would go and nothing is removed"`
	}
	type backupSnapshotDeleteOut struct {
		Backup snapshot `json:"backup" jsonschema:"the backup, as it was"`
		removal
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "backup_snapshot_delete",
		Description: "Remove a backup for good: what it held can no longer be restored from it. The space only it used is freed by the next garbage collection, not at once, as what it shares with other backups stays. A protected backup is refused until it is unprotected. Without confirm the answer says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupSnapshotDeleteIn) (*mcp.CallToolResult, backupSnapshotDeleteOut, error) {
		taken, err := in.checked()
		if err != nil {
			return nil, backupSnapshotDeleteOut{}, err
		}
		s, all, err := r.snapshotThere(ctx, in.snapshotIn, taken)
		if err != nil {
			return nil, backupSnapshotDeleteOut{}, err
		}

		out := backupSnapshotDeleteOut{Backup: s}
		out.goes("the backup %s, of %s, of which the space only it uses is freed by the next garbage collection", in.snapshotIn, sized(s.SizeBytes))
		if len(all) == 1 {
			out.goes("the last backup of %s in %s: none is left there", group(in.BackupType, in.BackupID), inNamespace(in.Datastore, in.Namespace))
		}
		if s.Protected {
			return nil, out, fmt.Errorf("%s is protected, so the server will not remove it: backup_snapshot_protect with protected false lets it go", in.snapshotIn)
		}
		if !in.Confirm {
			out.Note = "nothing was removed: confirm removes it"

			return nil, out, nil
		}

		if _, err := r.pbs.DeleteAdminDatastoreByStoreSnapshots(ctx, in.Datastore, pbs.DeleteAdminDatastoreByStoreSnapshotsOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: &taken}); err != nil {
			return nil, out, fmt.Errorf("%s was not removed: %w", in.snapshotIn, err)
		}
		switch _, _, err := r.snapshotThere(ctx, in.snapshotIn, taken); {
		case err == nil:
			return nil, out, fmt.Errorf("the server answered that %s was removed, and still has it", in.snapshotIn)
		case !errors.Is(err, errNoSnapshot):
			out.Note = "it was removed, and could not be looked for afterwards: " + err.Error()
		}
		out.done()

		return nil, out, nil
	})
}
