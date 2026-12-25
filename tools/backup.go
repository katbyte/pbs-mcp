package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// whereIn is where backups are: a datastore, and a namespace in it.
type whereIn struct {
	Datastore string `json:"datastore"           jsonschema:"the datastore, by name, as datastore_list gives it"`
	Namespace string `json:"namespace,omitempty" jsonschema:"the namespace in it, e.g. lab or lab/web, as namespace_list gives it; the datastore's top level unless given"`
}

// checked refuses a place with no datastore.
func (in whereIn) checked() error {
	if in.Datastore == "" {
		return errors.New("datastore is required: a datastore's name, as datastore_list gives it")
	}

	return nil
}

// backupTypes are the kinds of backup group there are.
var backupTypes = []string{"vm", "ct", "host"}

// groupIn names a backup group, or with neither of its fields every group.
type groupIn struct {
	BackupType string `json:"backup_type,omitempty" jsonschema:"the kind of guest: vm, ct or host"`
	BackupID   string `json:"backup_id,omitempty"   jsonschema:"the guest's number, or the host's name"`
}

// checked refuses a kind of backup there is not.
func (in groupIn) checked() error {
	if in.BackupType != "" && !slices.Contains(backupTypes, in.BackupType) {
		return fmt.Errorf("backup_type %q is not one: give vm, ct or host", in.BackupType)
	}

	return nil
}

// snapshot is one backup: a group's backup at one time.
type snapshot struct {
	Datastore  string   `json:"datastore"`
	Namespace  string   `json:"namespace,omitempty"`
	BackupType string   `json:"backup_type"`
	BackupID   string   `json:"backup_id"`
	BackupTime string   `json:"backup_time"           jsonschema:"when it was taken, in RFC 3339: with its group, what names it"`
	SizeBytes  int64    `json:"size_bytes,omitempty"  jsonschema:"how much it holds, in bytes, before what it shares with other backups is counted once; absent when the server does not say, as for a backup still being taken"`
	Protected  bool     `json:"protected"             jsonschema:"kept from every prune, and from being removed until it is unprotected"`
	Verified   string   `json:"verified,omitempty"    jsonschema:"ok or failed, as the last verify found it; absent when none has"`
	VerifyUPID string   `json:"verify_upid,omitempty" jsonschema:"the task that last verified it"`
	Encrypted  bool     `json:"encrypted"             jsonschema:"whether it was encrypted by the client that made it, so that it cannot be read without its key"`
	Owner      string   `json:"owner,omitempty"       jsonschema:"the user or token that made it, which alone may add to its group"`
	Comment    string   `json:"comment,omitempty"     jsonschema:"its note, as whoever made or edited it wrote"`
	Files      []string `json:"files"                 jsonschema:"the files it is made of: a disk image or archive each, its index and log"`
}

// snapshotOf is a backup as the server lists it, where it is.
func snapshotOf(where whereIn, s pbs.GetAdminDatastoreByStoreSnapshotsAnswer) snapshot {
	out := snapshot{Datastore: where.Datastore, Namespace: where.Namespace, BackupType: s.BackupType, BackupID: s.BackupId, BackupTime: unix(s.BackupTime), SizeBytes: s.Size, Protected: s.Protected, Owner: s.Owner, Comment: s.Comment, Files: make([]string, 0, len(s.Files))}
	if s.Verification != nil {
		out.Verified, out.VerifyUPID = s.Verification.State, s.Verification.Upid
	}
	for _, f := range s.Files {
		out.Files = append(out.Files, f.Filename)
		out.Encrypted = out.Encrypted || f.CryptMode == "encrypt"
	}

	return out
}

// snapshots are the backups in one place, newest first: of one group, of one kind, or every one.
func (r *registry) snapshots(ctx context.Context, where whereIn, of groupIn) ([]snapshot, error) {
	listed, err := r.pbs.GetAdminDatastoreByStoreSnapshots(ctx, where.Datastore, pbs.GetAdminDatastoreByStoreSnapshotsOptions{Ns: where.Namespace, BackupType: of.BackupType, BackupId: of.BackupID})
	if err != nil {
		return nil, fmt.Errorf("listing the backups in %s: %w", inNamespace(where.Datastore, where.Namespace), err)
	}

	out := make([]snapshot, 0, len(listed.Answer))
	for _, s := range listed.Answer {
		out = append(out, snapshotOf(where, s))
	}
	slices.SortFunc(out, func(a, b snapshot) int {
		return cmp.Or(cmp.Compare(b.BackupTime, a.BackupTime), cmp.Compare(a.BackupType, b.BackupType), cmp.Compare(a.BackupID, b.BackupID))
	})

	return out, nil
}

// backupGroup is a guest's or a host's backups in one place.
type backupGroup struct {
	Datastore  string   `json:"datastore"`
	Namespace  string   `json:"namespace,omitempty"`
	BackupType string   `json:"backup_type"`
	BackupID   string   `json:"backup_id"`
	Backups    int64    `json:"backups"             jsonschema:"how many backups it holds"`
	LastBackup string   `json:"last_backup"         jsonschema:"when its newest was taken, in RFC 3339"`
	Owner      string   `json:"owner,omitempty"     jsonschema:"the user or token that made it, which alone may add to it"`
	Comment    string   `json:"comment,omitempty"   jsonschema:"its note, as whoever wrote it wrote: often what the guest is"`
	Files      []string `json:"files"               jsonschema:"the files its newest backup is made of"`
}

// backupGroups are the groups in one place, by kind and then ID.
func (r *registry) backupGroups(ctx context.Context, where whereIn) ([]backupGroup, error) {
	listed, err := r.pbs.GetAdminDatastoreByStoreGroups(ctx, where.Datastore, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: where.Namespace})
	if err != nil {
		return nil, fmt.Errorf("listing the backup groups in %s: %w", inNamespace(where.Datastore, where.Namespace), err)
	}

	out := make([]backupGroup, 0, len(listed.Answer))
	for _, g := range listed.Answer {
		files := g.Files
		if files == nil {
			files = []string{}
		}
		out = append(out, backupGroup{Datastore: where.Datastore, Namespace: where.Namespace, BackupType: g.BackupType, BackupID: g.BackupId, Backups: g.BackupCount, LastBackup: unix(g.LastBackup), Owner: g.Owner, Comment: g.Comment, Files: files})
	}
	slices.SortFunc(out, func(a, b backupGroup) int {
		return cmp.Or(cmp.Compare(a.BackupType, b.BackupType), compareIDs(a.BackupID, b.BackupID))
	})

	return out, nil
}

// compareIDs orders backup IDs as a person would: guests by number, 99 before 100, and hosts by name after them.
func compareIDs(a, b string) int {
	if len(a) != len(b) && isNumber(a) && isNumber(b) {
		return cmp.Compare(len(a), len(b))
	}

	return cmp.Compare(a, b)
}

// isNumber says whether a text is digits alone.
func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// namespace is a place inside a datastore that holds backups apart from the rest, such as one per cluster or per tenant.
type namespace struct {
	Namespace string `json:"namespace"         jsonschema:"its path, e.g. lab or lab/web, which the tools about backups take"`
	Depth     int    `json:"depth"             jsonschema:"how far down it is: 1 for one at the top level"`
	Comment   string `json:"comment,omitempty" jsonschema:"what it is for, as whoever made it wrote"`
}

// namespaces are every namespace in a datastore, by path, without its top level.
func (r *registry) namespaces(ctx context.Context, store string) ([]namespace, error) {
	listed, err := r.pbs.GetAdminDatastoreByStoreNamespace(ctx, store)
	if err != nil {
		return nil, fmt.Errorf("listing the namespaces in %s: %w", store, err)
	}

	out := make([]namespace, 0, len(listed.Answer))
	for _, n := range listed.Answer {
		if n.Ns == "" {
			continue
		}
		out = append(out, namespace{Namespace: n.Ns, Depth: strings.Count(n.Ns, "/") + 1, Comment: n.Comment})
	}
	slices.SortFunc(out, func(a, b namespace) int { return cmp.Compare(a.Namespace, b.Namespace) })

	return out, nil
}

func registerBackupTools(r *registry) {
	type namespaceListIn struct {
		Datastore string `json:"datastore" jsonschema:"the datastore, by name, as datastore_list gives it"`
		mcpregistry.PageIn
	}
	type namespaceListOut struct {
		Namespaces []namespace `json:"namespaces"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "namespace_list",
		Description: "List the namespaces in a datastore: places inside it that hold backups apart from the rest, such as one per cluster or per tenant, at any depth. Backups at the datastore's top level are in no namespace, and the tools about backups find them when none is given.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in namespaceListIn) (*mcp.CallToolResult, namespaceListOut, error) {
		if err := (whereIn{Datastore: in.Datastore}).checked(); err != nil {
			return nil, namespaceListOut{}, err
		}

		all, err := r.namespaces(ctx, in.Datastore)
		if err != nil {
			return nil, namespaceListOut{}, err
		}

		out := namespaceListOut{}
		out.Namespaces, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type backupGroupListIn struct {
		whereIn
		mcpregistry.PageIn
	}
	type backupGroupListOut struct {
		Groups []backupGroup `json:"groups"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "backup_group_list",
		Description: "List the backup groups in a datastore, or in one namespace of it: a group is one guest's or host's backups, with how many it holds, when the newest was taken, and who made them. Only the one place is listed, not the namespaces under it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupGroupListIn) (*mcp.CallToolResult, backupGroupListOut, error) {
		if err := in.checked(); err != nil {
			return nil, backupGroupListOut{}, err
		}

		all, err := r.backupGroups(ctx, in.whereIn)
		if err != nil {
			return nil, backupGroupListOut{}, err
		}

		out := backupGroupListOut{}
		out.Groups, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type backupSnapshotListIn struct {
		whereIn
		groupIn
		mcpregistry.PageIn
	}
	type backupSnapshotListOut struct {
		Backups []snapshot `json:"backups" jsonschema:"the backups, newest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "backup_snapshot_list",
		Description: "List the backups in a datastore, or in one namespace of it, newest first: each one's size, whether the last verify found it good, whether it is protected from pruning, and whether it is encrypted. Narrow it to one group with backup_type and backup_id, or to one kind with backup_type alone.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupSnapshotListIn) (*mcp.CallToolResult, backupSnapshotListOut, error) {
		if err := errors.Join(in.whereIn.checked(), in.groupIn.checked()); err != nil {
			return nil, backupSnapshotListOut{}, err
		}

		all, err := r.snapshots(ctx, in.whereIn, in.groupIn)
		if err != nil {
			return nil, backupSnapshotListOut{}, err
		}

		out := backupSnapshotListOut{}
		out.Backups, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})
}
