package tools

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/pointer"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Keeping backups in order: their notes and owners, moving and removing a group or a namespace, what a backup holds, and a prune, verify or sync
// run once by hand.

// groupNamed names one backup group: a guest's or a host's backups in one place.
type groupNamed struct {
	BackupType string `json:"backup_type" jsonschema:"the kind of guest: vm, ct or host"`
	BackupID   string `json:"backup_id"   jsonschema:"the guest's number, or the host's name"`
	whereIn
}

// checked refuses a group not named whole.
func (in groupNamed) checked() error {
	if in.BackupType == "" || in.BackupID == "" {
		return errors.New("backup_type and backup_id are required: a group is named by them, as backup_group_list gives them")
	}

	return errors.Join(in.whereIn.checked(), groupIn{BackupType: in.BackupType}.checked())
}

// String is the group as a sentence names it: vm/100 in backups, namespace lab.
func (in groupNamed) String() string {
	return group(in.BackupType, in.BackupID) + " in " + inNamespace(in.Datastore, in.Namespace)
}

// groupThere is the group named, refused when there is none.
func (r *registry) groupThere(ctx context.Context, in groupNamed) (backupGroup, error) {
	all, err := r.backupGroups(ctx, in.whereIn)
	if err != nil {
		return backupGroup{}, err
	}
	i := slices.IndexFunc(all, func(g backupGroup) bool { return g.BackupType == in.BackupType && g.BackupID == in.BackupID })
	if i < 0 {
		return backupGroup{}, fmt.Errorf("there is no group %s: backup_group_list gives those there are", in)
	}

	return all[i], nil
}

// keepRules are how many backups a prune keeps, of each kind; a backup any rule keeps is kept.
type keepRules struct {
	KeepLast    int64 `json:"keep_last,omitempty"    jsonschema:"keep this many of the newest"`
	KeepHourly  int64 `json:"keep_hourly,omitempty"  jsonschema:"keep the newest of each of this many hours"`
	KeepDaily   int64 `json:"keep_daily,omitempty"   jsonschema:"keep the newest of each of this many days"`
	KeepWeekly  int64 `json:"keep_weekly,omitempty"  jsonschema:"keep the newest of each of this many weeks"`
	KeepMonthly int64 `json:"keep_monthly,omitempty" jsonschema:"keep the newest of each of this many months"`
	KeepYearly  int64 `json:"keep_yearly,omitempty"  jsonschema:"keep the newest of each of this many years"`
}

// checked refuses a prune with no rule, which would keep every backup and so do nothing.
func (k keepRules) checked() error {
	if k == (keepRules{}) {
		return errors.New("give at least one of keep_last, keep_hourly, keep_daily, keep_weekly, keep_monthly or keep_yearly: a prune with none keeps every backup")
	}

	return nil
}

// String is the rules in words: the last 3, 7 daily.
func (k keepRules) String() string {
	var out []string
	for _, rule := range []struct {
		n    int64
		what string
	}{{k.KeepLast, "the last %d"}, {k.KeepHourly, "%d hourly"}, {k.KeepDaily, "%d daily"}, {k.KeepWeekly, "%d weekly"}, {k.KeepMonthly, "%d monthly"}, {k.KeepYearly, "%d yearly"}} {
		if rule.n > 0 {
			out = append(out, fmt.Sprintf(rule.what, rule.n))
		}
	}

	return strings.Join(out, ", ")
}

// catalogKinds are the kinds of entry a backup's catalog has, by the letter the server gives each.
var catalogKinds = map[string]string{"d": "directory", "f": "file", "l": "symlink", "h": "hardlink", "c": "character device", "b": "block device", "p": "fifo", "s": "socket"}

func registerBackupUpkeep(r *registry) {
	type backupGroupUpdateIn struct {
		groupNamed
		Owner  string  `json:"owner,omitempty"   jsonschema:"the user or token to own it, which alone may add backups to it: a backup client's token, as user@realm!name"`
		MoveTo *string `json:"move_to,omitempty" jsonschema:"the namespace to move it to, in the same datastore; an empty string is the datastore's top level"`
		Merge  bool    `json:"merge,omitempty"   jsonschema:"when the namespace it moves to has a group of the same name, put its backups in that one: both must have the same owner, and no two backups the same time"`
		Wait   int     `json:"wait,omitempty"    jsonschema:"seconds to wait for a move to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun bool    `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	type backupGroupUpdateOut struct {
		taskOut
		Group *backupGroup `json:"group,omitempty" jsonschema:"the group as it is after the change; absent on a dry run and while a move runs"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "backup_group_update",
		Description: "Change a backup group: give it a new owner, which alone may add backups to it, such as the token of the backup client that now backs the guest up; or move it to another namespace in the same datastore. backup_notes_set changes its notes. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupGroupUpdateIn) (*mcp.CallToolResult, backupGroupUpdateOut, error) {
		if err := in.checked(); err != nil {
			return nil, backupGroupUpdateOut{}, err
		}
		g, err := r.groupThere(ctx, in.groupNamed)
		if err != nil {
			return nil, backupGroupUpdateOut{}, err
		}

		out := backupGroupUpdateOut{Changes: []string{}, DryRun: in.DryRun}
		if in.Owner != "" && in.Owner != g.Owner {
			out.did("would give %s to %s, from %s", "gave %s to %s, from %s", in.groupNamed, in.Owner, orNothing(g.Owner, "no one"))
		}
		move := in.MoveTo != nil && strings.Trim(*in.MoveTo, "/") != in.Namespace
		to := whereIn{Datastore: in.Datastore}
		if move {
			to.Namespace = strings.Trim(pointer.From(in.MoveTo), "/")
			have, err := r.namespaceNames(ctx, in.Datastore)
			if err != nil {
				return nil, backupGroupUpdateOut{}, err
			}
			if !slices.Contains(have, to.Namespace) {
				return nil, backupGroupUpdateOut{}, fmt.Errorf("%s has no namespace %s to move it to: namespace_create makes it", in.Datastore, to.Namespace)
			}
			there, err := r.backupGroups(ctx, to)
			if err != nil {
				return nil, backupGroupUpdateOut{}, err
			}
			if slices.ContainsFunc(there, func(t backupGroup) bool { return t.BackupType == in.BackupType && t.BackupID == in.BackupID }) && !in.Merge {
				return nil, backupGroupUpdateOut{}, fmt.Errorf("%s has a group %s already: merge puts the backups in it", inNamespace(to.Datastore, to.Namespace), group(in.BackupType, in.BackupID))
			}
			out.did("would move %s to %s", "moved %s to %s", in.groupNamed, inNamespace(to.Datastore, to.Namespace))
		}
		if len(out.Changes) == 0 {
			out.noted("%s is as asked already", in.groupNamed)
			out.Group = &g

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}

		if in.Owner != "" && in.Owner != g.Owner {
			if _, err := r.pbs.PostAdminDatastoreByStoreChangeOwner(ctx, in.Datastore, pbs.PostAdminDatastoreByStoreChangeOwnerRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, NewOwner: in.Owner}); err != nil {
				return nil, backupGroupUpdateOut{}, fmt.Errorf("%s was not given to %s: %w", in.groupNamed, in.Owner, err)
			}
		}
		at := in.groupNamed
		if move {
			res, err := r.pbs.PostAdminDatastoreByStoreMoveGroup(ctx, in.Datastore, pbs.PostAdminDatastoreByStoreMoveGroupRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, TargetNs: to.Namespace, MergeGroup: new(in.Merge)})
			if out.Task, err = r.followed(ctx, &out.changed, "moving "+in.String(), res.Answer, err, in.Wait); err != nil {
				return nil, backupGroupUpdateOut{}, err
			}
			if out.Task.Status == running {
				return nil, out, nil
			}
			at.whereIn = to
		}
		if now, err := r.groupThere(ctx, at); err == nil {
			out.Group = &now
		}

		return nil, out, nil
	})

	type backupGroupDeleteIn struct {
		groupNamed
		Confirm bool `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	type backupGroupDeleteOut struct {
		removal
		RemovedBackups int64 `json:"removed_backups,omitempty" jsonschema:"how many backups went"`
		KeptProtected  int64 `json:"kept_protected,omitempty"  jsonschema:"how many protected backups were left, which keep the group"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "backup_group_delete",
		Description: "Remove a backup group: every backup of a guest or a host in one place, for good. A protected backup is never removed, and keeps the group. The space only they used is freed by the next garbage collection. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupGroupDeleteIn) (*mcp.CallToolResult, backupGroupDeleteOut, error) {
		if err := in.checked(); err != nil {
			return nil, backupGroupDeleteOut{}, err
		}
		if _, err := r.groupThere(ctx, in.groupNamed); err != nil {
			return nil, backupGroupDeleteOut{}, err
		}
		backups, err := r.snapshots(ctx, in.whereIn, groupIn{BackupType: in.BackupType, BackupID: in.BackupID})
		if err != nil {
			return nil, backupGroupDeleteOut{}, err
		}
		protected := 0
		for _, s := range backups {
			if s.Protected {
				protected++
			}
		}

		out := backupGroupDeleteOut{}
		out.goes("the group %s: %d backups, for good", in.groupNamed, len(backups)-protected)
		if protected > 0 {
			out.Note = fmt.Sprintf("%d protected backups stay, and with them the group: backup_snapshot_protect with protected false lets each go", protected)
		}
		if !in.Confirm {
			out.Note = joined(out.Note, "nothing was removed: call again with confirm to remove it")

			return nil, out, nil
		}

		res, err := r.pbs.DeleteAdminDatastoreByStoreGroups(ctx, in.Datastore, pbs.DeleteAdminDatastoreByStoreGroupsOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, ErrorOnProtected: new(false)})
		if err != nil {
			return nil, backupGroupDeleteOut{}, fmt.Errorf("%s was not removed: %w", in.groupNamed, err)
		}
		out.done()
		if res.Answer != nil {
			out.RemovedBackups, out.KeptProtected = res.Answer.RemovedSnapshots, res.Answer.ProtectedSnapshots
		}

		return nil, out, nil
	})

	type notesIn struct {
		groupNamed
		BackupTime string `json:"backup_time,omitempty" jsonschema:"when the backup was taken, in RFC 3339, as backup_snapshot_list gives it: that backup's notes; the group's without it"`
	}
	notesOf := func(in notesIn) (string, *int64, error) {
		if err := in.checked(); err != nil {
			return "", nil, err
		}
		if in.BackupTime == "" {
			return "the group " + in.String(), nil, nil
		}
		taken, err := parseTime("backup_time", in.BackupTime)
		if err != nil {
			return "", nil, err
		}

		return snapshotIn{whereIn: in.whereIn, BackupType: in.BackupType, BackupID: in.BackupID, BackupTime: in.BackupTime}.String(), &taken, nil
	}
	readNotes := func(ctx context.Context, in notesIn, taken *int64) (string, error) {
		if taken == nil {
			res, err := r.pbs.GetAdminDatastoreByStoreGroupNotes(ctx, in.Datastore, pbs.GetAdminDatastoreByStoreGroupNotesOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID})
			if err != nil || res.Answer == nil {
				return "", err
			}

			return *res.Answer, nil
		}
		res, err := r.pbs.GetAdminDatastoreByStoreNotes(ctx, in.Datastore, pbs.GetAdminDatastoreByStoreNotesOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: taken})
		if err != nil || res.Answer == nil {
			return "", err
		}

		return *res.Answer, nil
	}
	type notesOut struct {
		Of    string   `json:"of"    jsonschema:"the group or backup the notes are of"`
		Lines []string `json:"lines" jsonschema:"its notes, line by line; the first is what backup_group_list and backup_snapshot_list give as its comment"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "backup_notes_get",
		Description: "Read the notes of a backup group, or of one backup: whatever whoever made or kept it wrote, such as what the guest is or why a backup is kept. The lists give only the first line.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in notesIn) (*mcp.CallToolResult, notesOut, error) {
		of, taken, err := notesOf(in)
		if err != nil {
			return nil, notesOut{}, err
		}
		notes, err := readNotes(ctx, in, taken)
		if err != nil {
			return nil, notesOut{}, fmt.Errorf("reading the notes of %s: %w", of, err)
		}

		lines := []string{}
		if notes = strings.TrimRight(notes, "\n"); notes != "" {
			lines = strings.Split(notes, "\n")
		}

		return nil, notesOut{Of: of, Lines: lines}, nil
	})

	type notesSetIn struct {
		notesIn
		Notes  string `json:"notes"             jsonschema:"the notes, whole, in place of those there are, a line break between lines; an empty string clears them"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "backup_notes_set",
		Description: "Write the notes of a backup group, or of one backup, in place of those there are: what the guest is, or why a backup is kept. The first line shows in the lists. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in notesSetIn) (*mcp.CallToolResult, changed, error) {
		of, taken, err := notesOf(in.notesIn)
		if err != nil {
			return nil, changed{}, err
		}
		was, err := readNotes(ctx, in.notesIn, taken)
		if err != nil {
			return nil, changed{}, fmt.Errorf("reading the notes of %s: %w", of, err)
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		switch {
		case strings.TrimSpace(was) == strings.TrimSpace(in.Notes):
			out.noted("the notes of %s are as asked already", of)

			return nil, out, nil
		case in.Notes == "":
			out.did("would clear the notes of %s", "cleared the notes of %s", of)
		default:
			out.did("would write the notes of %s: %s", "wrote the notes of %s: %s", of, strings.Join(strings.Split(in.Notes, "\n"), " / "))
		}
		if in.DryRun {
			return nil, out, nil
		}

		if taken == nil {
			_, err = r.pbs.PutAdminDatastoreByStoreGroupNotes(ctx, in.Datastore, pbs.PutAdminDatastoreByStoreGroupNotesRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, Notes: in.Notes})
		} else {
			_, err = r.pbs.PutAdminDatastoreByStoreNotes(ctx, in.Datastore, pbs.PutAdminDatastoreByStoreNotesRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: *taken, Notes: in.Notes})
		}
		if err != nil {
			return nil, changed{}, fmt.Errorf("the notes of %s were not written: %w", of, err)
		}

		return nil, out, nil
	})

	type snapshotFilesIn struct {
		snapshotIn
		Path string `json:"path,omitempty" jsonschema:"a place inside its archives to list, as an entry's path gives it: / for the archives that can be looked into, /root.pxar.didx for the top of one; the backup's own files without it"`
		mcpregistry.PageIn
	}
	type snapshotFile struct {
		Name      string `json:"name"       jsonschema:"its name"`
		SizeBytes int64  `json:"size_bytes" jsonschema:"its size, in bytes, as stored"`
		CryptMode string `json:"crypt_mode" jsonschema:"none; encrypt, when it cannot be read without the client's key; or sign-only"`
	}
	type catalogEntry struct {
		Name string `json:"name" jsonschema:"its name"`
		Path string `json:"path" jsonschema:"where it is, as path takes it to list what is in it"`
		Kind string `json:"kind" jsonschema:"directory, file, symlink, hardlink, fifo, socket, character device or block device"`
		Leaf bool   `json:"leaf" jsonschema:"whether nothing is in it to list"`
	}
	type snapshotFilesOut struct {
		Files   []snapshotFile `json:"files,omitempty"   jsonschema:"the files the backup is made of: a disk image or archive each, its catalog, its index and its log"`
		Entries []catalogEntry `json:"entries,omitempty" jsonschema:"what is at path in its archives"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "backup_snapshot_files",
		Description: "List what a backup holds: its own files, a disk image or archive each; or, with path, what is inside its file archives, folder by folder, as a restore would find it. A disk image cannot be looked into, and an encrypted backup's archives cannot be without its key.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in snapshotFilesIn) (*mcp.CallToolResult, snapshotFilesOut, error) {
		taken, err := in.checked()
		if err != nil {
			return nil, snapshotFilesOut{}, err
		}
		if _, _, err := r.snapshotThere(ctx, in.snapshotIn, taken); err != nil {
			return nil, snapshotFilesOut{}, err
		}

		out := snapshotFilesOut{}
		if in.Path == "" {
			var res pbs.GetAdminDatastoreByStoreFilesResponse
			if res, err = r.pbs.GetAdminDatastoreByStoreFiles(ctx, in.Datastore, pbs.GetAdminDatastoreByStoreFilesOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: &taken}); err != nil {
				return nil, snapshotFilesOut{}, fmt.Errorf("listing the files of %s: %w", in.snapshotIn, err)
			}
			all := make([]snapshotFile, 0, len(res.Answer))
			for _, f := range res.Answer {
				all = append(all, snapshotFile{Name: f.Filename, SizeBytes: f.Size, CryptMode: f.CryptMode})
			}
			out.Files, out.PageOut = mcpregistry.Page(all, in.PageIn)

			return nil, out, nil
		}

		at := path.Clean("/" + in.Path)
		res, err := r.pbs.GetAdminDatastoreByStoreCatalog(ctx, in.Datastore, pbs.GetAdminDatastoreByStoreCatalogOptions{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, BackupTime: &taken, Filepath: base64.StdEncoding.EncodeToString([]byte(at))})
		if err != nil {
			return nil, snapshotFilesOut{}, fmt.Errorf("listing %s in %s: %w", at, in.snapshotIn, err)
		}
		all := make([]catalogEntry, 0, len(res.Answer))
		for _, e := range res.Answer {
			where, err := base64.StdEncoding.DecodeString(e.Filepath)
			if err != nil {
				return nil, snapshotFilesOut{}, fmt.Errorf("the server named an entry of %s in a way that does not read: %q", at, e.Filepath)
			}
			all = append(all, catalogEntry{Name: e.Text, Path: path.Clean("/" + string(where)), Kind: cmp.Or(catalogKinds[e.Type], e.Type), Leaf: e.Leaf})
		}
		slices.SortFunc(all, func(a, b catalogEntry) int { return cmp.Compare(a.Name, b.Name) })
		out.Entries, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type backupPruneIn struct {
		whereIn
		groupIn
		keepRules
		MaxDepth *int64 `json:"max_depth,omitempty" jsonschema:"for a whole datastore or namespace, how many levels of namespaces under it to prune too: 0 for none; every level unless given"`
		Confirm  bool   `json:"confirm,omitempty"   jsonschema:"remove the backups the rules do not keep: without this nothing is removed, and the answer says what would go"`
		Wait     int    `json:"wait,omitempty"      jsonschema:"for a whole datastore or namespace, seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
	}
	type pruned struct {
		BackupType string `json:"backup_type"`
		BackupID   string `json:"backup_id"`
		BackupTime string `json:"backup_time" jsonschema:"when it was taken, in RFC 3339"`
		Kept       bool   `json:"kept"        jsonschema:"whether the rules keep it, or it is protected"`
	}
	type backupPruneOut struct {
		removal
		Backups []pruned `json:"backups,omitempty" jsonschema:"for one group, each of its backups and whether it is kept; absent for a whole datastore, whose task log says"`
		Task    *task    `json:"task,omitempty"    jsonschema:"for a whole datastore or namespace, the task that prunes it, as it stood once the wait was over"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "backup_prune",
		Description: "Prune once by hand, by keep rules given here: one backup group, or every group in a datastore or a namespace and those under it. A backup no rule keeps is removed, unless protected. Without confirm it says what would go and removes nothing: for one group, backup by backup; for more, in its task's log.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupPruneIn) (*mcp.CallToolResult, backupPruneOut, error) {
		if err := errors.Join(in.whereIn.checked(), in.groupIn.checked(), in.keepRules.checked()); err != nil {
			return nil, backupPruneOut{}, err
		}
		if (in.BackupType == "") != (in.BackupID == "") {
			return nil, backupPruneOut{}, errors.New("backup_type and backup_id go together: both for one group, neither for every group")
		}
		dry := !in.Confirm
		out := backupPruneOut{}

		if in.BackupID != "" {
			g := groupNamed{whereIn: in.whereIn, BackupType: in.BackupType, BackupID: in.BackupID}
			if _, err := r.groupThere(ctx, g); err != nil {
				return nil, backupPruneOut{}, err
			}
			k := in.keepRules
			res, err := r.pbs.PostAdminDatastoreByStorePrune(ctx, in.Datastore, pbs.PostAdminDatastoreByStorePruneRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, DryRun: new(dry), KeepLast: k.KeepLast, KeepHourly: k.KeepHourly, KeepDaily: k.KeepDaily, KeepWeekly: k.KeepWeekly, KeepMonthly: k.KeepMonthly, KeepYearly: k.KeepYearly})
			if err != nil {
				return nil, backupPruneOut{}, fmt.Errorf("pruning %s: %w", g, err)
			}
			for _, p := range res.Answer {
				out.Backups = append(out.Backups, pruned{BackupType: p.BackupType, BackupID: p.BackupId, BackupTime: unix(p.BackupTime), Kept: p.Keep})
				if !p.Keep {
					out.goes("the backup of %s taken %s", g, unix(p.BackupTime))
				}
			}
			slices.SortFunc(out.Backups, func(a, b pruned) int { return cmp.Compare(b.BackupTime, a.BackupTime) })
			if len(out.WouldGo) == 0 {
				out.Note = fmt.Sprintf("keeping %s keeps every backup of %s, so none goes", in.keepRules, g)
				out.Removed = in.Confirm

				return nil, out, nil
			}
			if dry {
				out.Note = "nothing was removed: call again with confirm to remove them"

				return nil, out, nil
			}
			out.done()

			return nil, out, nil
		}

		k := in.keepRules
		res, err := r.pbs.PostAdminDatastoreByStorePruneDatastore(ctx, in.Datastore, pbs.PostAdminDatastoreByStorePruneDatastoreRequest{Ns: in.Namespace, MaxDepth: in.MaxDepth, DryRun: new(dry), KeepLast: k.KeepLast, KeepHourly: k.KeepHourly, KeepDaily: k.KeepDaily, KeepWeekly: k.KeepWeekly, KeepMonthly: k.KeepMonthly, KeepYearly: k.KeepYearly})
		var said changed
		what := "pruning " + inNamespace(in.Datastore, in.Namespace)
		if out.Task, err = r.followed(ctx, &said, what, res.Answer, err, in.Wait); err != nil {
			return nil, backupPruneOut{}, err
		}
		out.goes("the backups in %s and the namespaces under it that keeping %s does not keep", inNamespace(in.Datastore, in.Namespace), in.keepRules)
		if dry {
			out.Note = joined(said.Note, "nothing was removed: task_log of its task says which would go, and confirm removes them")

			return nil, out, nil
		}
		out.done()
		out.Note = joined(said.Note, "task_log of its task says which went")

		return nil, out, nil
	})

	type backupVerifyIn struct {
		whereIn
		groupIn
		BackupTime        string `json:"backup_time,omitempty"         jsonschema:"one backup of the group alone, by when it was taken, in RFC 3339"`
		SkipVerified      bool   `json:"skip_verified,omitempty"       jsonschema:"leave out backups a verify found sound, unless outdated_after_days has passed since"`
		OutdatedAfterDays int64  `json:"outdated_after_days,omitempty" jsonschema:"with skip_verified, verify again a backup last verified this many days ago or more"`
		MaxDepth          *int64 `json:"max_depth,omitempty"           jsonschema:"for a whole datastore or namespace, how many levels of namespaces under it to verify too: 0 for none; every level unless given"`
		Wait              int    `json:"wait,omitempty"                jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "backup_verify",
		Description: "Verify backups once by hand: read every chunk of each and check it against its checksum, so a backup that could not be restored is found before it is needed. One backup, one group, or every backup in a datastore or a namespace and those under it. Each backup verified is marked sound or failed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupVerifyIn) (*mcp.CallToolResult, taskOut, error) {
		if err := errors.Join(in.whereIn.checked(), in.groupIn.checked()); err != nil {
			return nil, taskOut{}, err
		}
		if (in.BackupType == "") != (in.BackupID == "") || (in.BackupTime != "" && in.BackupID == "") {
			return nil, taskOut{}, errors.New("backup_type and backup_id go together, for one group, and backup_time needs them, for one backup")
		}
		req := pbs.PostAdminDatastoreByStoreVerifyRequest{Ns: in.Namespace, BackupType: in.BackupType, BackupId: in.BackupID, IgnoreVerified: new(in.SkipVerified), OutdatedAfter: in.OutdatedAfterDays, MaxDepth: in.MaxDepth}
		what := inNamespace(in.Datastore, in.Namespace)
		switch {
		case in.BackupTime != "":
			taken, err := parseTime("backup_time", in.BackupTime)
			if err != nil {
				return nil, taskOut{}, err
			}
			req.BackupTime = taken
			what = snapshotIn{whereIn: in.whereIn, BackupType: in.BackupType, BackupID: in.BackupID, BackupTime: in.BackupTime}.String()
		case in.BackupID != "":
			what = groupNamed{whereIn: in.whereIn, BackupType: in.BackupType, BackupID: in.BackupID}.String()
		}

		res, err := r.pbs.PostAdminDatastoreByStoreVerify(ctx, in.Datastore, req)
		if err != nil {
			return nil, taskOut{}, fmt.Errorf("verifying %s: %w", what, err)
		}
		if res.Answer == nil || *res.Answer == "" {
			return nil, taskOut{}, fmt.Errorf("the server started verifying %s and did not say as which task: task_list finds it", what)
		}
		out := taskOut{Changes: []string{}}
		t, err := r.waitFor(ctx, *res.Answer, mcpregistry.WaitFor(min(in.Wait, longestWait), madeWait))
		if err != nil {
			t = startedTask(*res.Answer)
			out.noted("where the task stands could not be read (%v): task_get follows it", err)
		}
		out.Task = &t
		out.did("", "verified %s", what)
		switch {
		case t.Status == running:
			out.Changes = []string{"started verifying " + what}
			out.noted("it is still running: task_get with its upid says how it goes")
		case !t.OK && !strings.HasPrefix(t.Status, "WARNINGS"):
			out.noted("some backups failed to verify (%s): task_log of its task says which, and backup_snapshot_list marks each failed", t.Status)
		}

		return nil, out, nil
	})

	type datastoreSyncIn struct {
		Direction       string   `json:"direction"                  jsonschema:"pull, to copy backups into a datastore here from a remote or another datastore here; or push, to copy them from a datastore here to a remote"`
		Datastore       string   `json:"datastore"                  jsonschema:"the datastore here: copied into on a pull, from on a push"`
		Namespace       string   `json:"namespace,omitempty"        jsonschema:"the namespace in it; its top level unless given"`
		Remote          string   `json:"remote,omitempty"           jsonschema:"the other server, as remote_list gives it; on a pull without it, the other datastore is one here"`
		RemoteDatastore string   `json:"remote_datastore"           jsonschema:"the datastore on the other side"`
		RemoteNamespace string   `json:"remote_namespace,omitempty" jsonschema:"the namespace in it; its top level unless given"`
		Groups          []string `json:"groups,omitempty"           jsonschema:"which groups alone to copy: type:vm, group:vm/100, or regex: and a pattern; every group without it"`
		RemoveVanished  bool     `json:"remove_vanished,omitempty"  jsonschema:"remove from the copy the backups the source no longer has"`
		TransferLast    int64    `json:"transfer_last,omitempty"    jsonschema:"copy only this many of each group's newest backups"`
		MaxDepth        *int64   `json:"max_depth,omitempty"        jsonschema:"how many levels of namespaces under it to copy too: 0 for none; every level unless given"`
		Keys            []string `json:"keys,omitempty"             jsonschema:"on a push, the one key to encrypt what goes out with; on a pull, the keys to decrypt what comes in with: each as encryption_key_list names it"`
		VerifiedOnly    bool     `json:"verified_only,omitempty"    jsonschema:"copy only backups that passed their last verify"`
		EncryptedOnly   bool     `json:"encrypted_only,omitempty"   jsonschema:"copy only backups that are encrypted"`
		Wait            int      `json:"wait,omitempty"             jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "datastore_sync",
		Description: "Copy backups once by hand between a datastore here and another: pull them in from a remote server, or another datastore here; or push them out to a remote. Backups the copy has already are left as they are. sync_job_run runs a sync job by its own settings.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreSyncIn) (*mcp.CallToolResult, taskOut, error) {
		switch {
		case in.Direction != "pull" && in.Direction != "push":
			return nil, taskOut{}, fmt.Errorf("direction is pull or push, not %q", in.Direction)
		case in.Datastore == "" || in.RemoteDatastore == "":
			return nil, taskOut{}, errors.New("datastore and remote_datastore are required: the datastore here, and the one on the other side")
		case in.Direction == "push" && in.Remote == "":
			return nil, taskOut{}, errors.New("a push needs remote: only a remote server is pushed to, and another datastore here is pulled into instead")
		case in.Remote == "" && in.RemoteDatastore == in.Datastore:
			return nil, taskOut{}, errors.New("a datastore is not copied into itself, not even into another of its namespaces: name another datastore, or use namespace_move")
		case in.Direction == "push" && len(in.Keys) > 1:
			return nil, taskOut{}, fmt.Errorf("a push encrypts with one key, not %d", len(in.Keys))
		}

		from, to := inNamespace(in.RemoteDatastore, in.RemoteNamespace), inNamespace(in.Datastore, in.Namespace)
		if in.Remote != "" {
			from = in.Remote + "'s " + from
		}
		if in.Direction == "push" {
			from, to = to, in.Remote+"'s "+inNamespace(in.RemoteDatastore, in.RemoteNamespace)
		}
		what := fmt.Sprintf("copying the backups from %s to %s", from, to)

		var res struct{ Answer *string }
		var err error
		if in.Direction == "pull" {
			got, e := r.pbs.PostPull(ctx, pbs.PostPullRequest{Store: in.Datastore, Ns: in.Namespace, Remote: in.Remote, RemoteStore: in.RemoteDatastore, RemoteNs: in.RemoteNamespace, GroupFilter: in.Groups, RemoveVanished: new(in.RemoveVanished), TransferLast: in.TransferLast, MaxDepth: in.MaxDepth, DecryptionKeys: in.Keys, VerifiedOnly: new(in.VerifiedOnly), EncryptedOnly: new(in.EncryptedOnly)})
			res.Answer, err = got.Answer, e
		} else {
			got, e := r.pbs.PostPush(ctx, pbs.PostPushRequest{Store: in.Datastore, Ns: in.Namespace, Remote: in.Remote, RemoteStore: in.RemoteDatastore, RemoteNs: in.RemoteNamespace, GroupFilter: in.Groups, RemoveVanished: new(in.RemoveVanished), TransferLast: in.TransferLast, MaxDepth: in.MaxDepth, EncryptionKey: strings.Join(in.Keys, ""), VerifiedOnly: new(in.VerifiedOnly), EncryptedOnly: new(in.EncryptedOnly)})
			res.Answer, err = got.Answer, e
		}

		out := taskOut{Changes: []string{}}
		if out.Task, err = r.followed(ctx, &out.changed, what, res.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		if out.Task.Status == running {
			out.did("", "started %s", what)
		} else {
			out.did("", "copied the backups from %s to %s", from, to)
		}

		return nil, out, nil
	})

	type namespaceMoveIn struct {
		Namespace  string `json:"namespace"             jsonschema:"the namespace to move, with those above it: pve/cluster-a"`
		To         string `json:"to"                    jsonschema:"where it goes, with those above it: archive/cluster-a; the namespace above must be there"`
		Datastore  string `json:"datastore"             jsonschema:"the datastore, by name, as datastore_list gives it"`
		Merge      bool   `json:"merge,omitempty"       jsonschema:"when a group is there already, put the moved backups in it: both must have the same owner, and no two backups the same time"`
		KeepSource bool   `json:"keep_source,omitempty" jsonschema:"keep the namespace it moved from, empty; it is removed unless given"`
		Wait       int    `json:"wait,omitempty"        jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun     bool   `json:"dry_run,omitempty"     jsonschema:"say what would move, and move nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "namespace_move",
		Description: "Move a namespace, with every namespace and backup under it, to another place in the same datastore: to rename it, or to put it under another. A token granted a role on the old place has none on the new until it is granted one there. dry_run says what would move.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in namespaceMoveIn) (*mcp.CallToolResult, taskOut, error) {
		ns, to := strings.Trim(in.Namespace, "/"), strings.Trim(in.To, "/")
		if in.Datastore == "" || ns == "" || to == "" {
			return nil, taskOut{}, errors.New("datastore, namespace and to are required: the datastore, the namespace to move, and where it goes")
		}
		if to == ns || strings.HasPrefix(to, ns+"/") {
			return nil, taskOut{}, fmt.Errorf("%s cannot be moved into itself", ns)
		}
		have, err := r.namespaceNames(ctx, in.Datastore)
		if err != nil {
			return nil, taskOut{}, err
		}
		if !slices.Contains(have, ns) {
			return nil, taskOut{}, fmt.Errorf("%s has no namespace %s", in.Datastore, ns)
		}
		if parent, _ := path.Split(to); parent != "" && !slices.Contains(have, strings.TrimSuffix(parent, "/")) {
			return nil, taskOut{}, fmt.Errorf("%s has no namespace %s to move it into: namespace_create makes it", in.Datastore, strings.TrimSuffix(parent, "/"))
		}

		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would move %s, and everything under it, to %s", "moved %s, and everything under it, to %s", inNamespace(in.Datastore, ns), to)
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAdminDatastoreByStoreMoveNamespace(ctx, in.Datastore, pbs.PostAdminDatastoreByStoreMoveNamespaceRequest{Ns: ns, TargetNs: to, MergeGroups: new(in.Merge), DeleteSource: new(!in.KeepSource)})
		if out.Task, err = r.followed(ctx, &out.changed, "moving "+inNamespace(in.Datastore, ns), res.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}

		return nil, out, nil
	})
}
