package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/pointer"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tape: the drives, the tapes and what is on them, writing backups to tape and reading them back, and the keys tapes are encrypted with. Drives
// and changers themselves are set up on the server, where their hardware is: the server takes one only by a device it can see, and lists those to
// root alone.

// driveActions are what tape_drive_control does to a drive, and what each says once done.
var driveActions = map[string]string{
	"load":      "loaded a tape into",
	"unload":    "unloaded the tape in",
	"eject":     "ejected the tape in",
	"rewind":    "rewound the tape in",
	"clean":     "cleaned",
	"inventory": "read the labels of the tapes in the changer of",
	"catalog":   "read the catalog of the tape in",
	"export":    "moved a tape to an export slot of the changer of",
}

// tape is one tape the server knows.
type tape struct {
	Label        string `json:"label"`
	UUID         string `json:"uuid"`
	Pool         string `json:"pool,omitempty"           jsonschema:"the media pool it is in; absent for one not in any"`
	Status       string `json:"status"                   jsonschema:"writable, full, unknown, damaged or retired"`
	Location     string `json:"location"                 jsonschema:"online in a drive or changer, offline, or vault and the vault's name"`
	MediaSet     string `json:"media_set,omitempty"      jsonschema:"the media set it is part of, by name"`
	MediaSetUUID string `json:"media_set_uuid,omitempty" jsonschema:"the media set's UUID, which tape_restore takes"`
	SeqNr        int    `json:"seq_nr,omitempty"         jsonschema:"where in its media set it comes, from 0"`
	BytesUsed    int    `json:"bytes_used,omitempty"`
	Expired      bool   `json:"expired"                  jsonschema:"whether its media set is past the pool's retention, so it may be written over"`
	Catalog      bool   `json:"catalog"                  jsonschema:"whether the server has its catalog, of what is on it"`
}

// tapes is every tape the server knows, by label, of one pool alone when pool is given.
func (r *registry) tapes(ctx context.Context, pool string) ([]tape, error) {
	res, err := r.pbs.GetTapeMediaList(ctx, pbs.GetTapeMediaListOptions{Pool: pool})
	if err != nil {
		return nil, fmt.Errorf("listing the tapes: %w", err)
	}
	all := make([]tape, 0, len(res.Answer))
	for _, m := range res.Answer {
		all = append(all, tape{Label: m.LabelText, UUID: m.Uuid, Pool: m.Pool, Status: m.Status, Location: m.Location, MediaSet: m.MediaSetName, MediaSetUUID: m.MediaSetUuid, SeqNr: m.SeqNr, BytesUsed: m.BytesUsed, Expired: m.Expired, Catalog: m.Catalog})
	}
	slices.SortFunc(all, func(a, b tape) int { return cmp.Compare(a.Label, b.Label) })

	return all, nil
}

// tapeLabelled is the tape with a label, or an error naming those there are.
func (r *registry) tapeLabelled(ctx context.Context, label string) (tape, error) {
	all, err := r.tapes(ctx, "")
	if err != nil {
		return tape{}, err
	}
	labels := make([]string, 0, len(all))
	for _, t := range all {
		if t.Label == label {
			return t, nil
		}
		labels = append(labels, t.Label)
	}

	return tape{}, fmt.Errorf("there is no tape labelled %q: there are %s", label, orList(labels))
}

// password is the text of a file that holds a password, so a password is never in the chat: path names it, and name is the argument it came by.
func password(name, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("%s is required: a file holding the password, on the machine this MCP server runs on", name)
	}
	text, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", name, err)
	}
	if pw := strings.TrimRight(string(text), "\r\n"); pw != "" {
		return pw, nil
	}

	return "", fmt.Errorf("%s %s is empty", name, path)
}

func registerTapeTools(r *registry) {
	type drive struct {
		Name     string `json:"name"`
		Path     string `json:"path"               jsonschema:"its device on the server"`
		Vendor   string `json:"vendor,omitempty"`
		Model    string `json:"model,omitempty"`
		Serial   string `json:"serial,omitempty"`
		Changer  string `json:"changer,omitempty"  jsonschema:"the changer that loads its tapes, if it has one"`
		State    string `json:"state,omitempty"    jsonschema:"what it is busy with, as a task's ID, if anything"`
		Activity string `json:"activity,omitempty" jsonschema:"what the drive itself says it is doing: reading, writing, rewinding and so on"`
	}
	type changer struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Vendor string `json:"vendor,omitempty"`
		Model  string `json:"model,omitempty"`
		Serial string `json:"serial,omitempty"`
	}
	type drivesOut struct {
		Drives   []drive   `json:"drives"   jsonschema:"the tape drives, by name"`
		Changers []changer `json:"changers" jsonschema:"the changers that load tapes into them, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tape_drive_list",
		Description: "List the server's tape drives and the changers that load them: each one's device, model, and what it is busy with. Drives and changers are set up on the server itself, where their hardware is. A virtual drive, as a test server has, is not listed here, and is used by its name all the same.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, drivesOut, error) {
		res, err := r.pbs.GetTapeDrive(ctx)
		if err != nil {
			return nil, drivesOut{}, fmt.Errorf("listing the tape drives: %w", err)
		}
		changers, err := r.pbs.GetTapeChanger(ctx)
		if err != nil {
			return nil, drivesOut{}, fmt.Errorf("listing the changers: %w", err)
		}
		all := make([]drive, 0, len(res.Answer))
		for _, d := range res.Answer {
			all = append(all, drive{Name: d.Name, Path: d.Path, Vendor: d.Vendor, Model: d.Model, Serial: d.Serial, Changer: d.Changer, State: d.State, Activity: d.Activity})
		}
		slices.SortFunc(all, func(a, b drive) int { return cmp.Compare(a.Name, b.Name) })
		out := drivesOut{Changers: make([]changer, 0, len(changers.Answer))}
		for _, c := range changers.Answer {
			out.Changers = append(out.Changers, changer{Name: c.Name, Path: c.Path, Vendor: c.Vendor, Model: c.Model, Serial: c.Serial})
		}
		slices.SortFunc(out.Changers, func(a, b changer) int { return cmp.Compare(a.Name, b.Name) })
		out.Drives, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type mediaListIn struct {
		Pool  string `json:"pool,omitempty"  jsonschema:"one media pool's tapes alone"`
		Drive string `json:"drive,omitempty" jsonschema:"in place of every tape the server knows, those in this drive's changer now, as their labels say: new ones, unknown to the server, among them"`
		mcpregistry.PageIn
	}
	type inDrive struct {
		Label string `json:"label"`
		UUID  string `json:"uuid,omitempty" jsonschema:"absent for a tape the server has not labelled, or does not know"`
		Known bool   `json:"known"          jsonschema:"whether the server knows it: one it does not is labelled with tape_label before it is used"`
	}
	type mediaListOut struct {
		Tapes   []tape    `json:"tapes,omitempty"    jsonschema:"the tapes, by label"`
		InDrive []inDrive `json:"in_drive,omitempty" jsonschema:"with drive, the tapes in its changer, by label"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tape_media_list",
		Description: "List the tapes the server knows: each one's pool, whether it is writable or full, where it is, which media set it holds, and whether its media set may be written over. With drive, the tapes in that drive's changer now, which finds new ones to label.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mediaListIn) (*mcp.CallToolResult, mediaListOut, error) {
		out := mediaListOut{}
		if in.Drive != "" {
			res, err := r.pbs.GetTapeDriveByDriveInventory(ctx, in.Drive)
			if err != nil {
				return nil, mediaListOut{}, fmt.Errorf("reading the tapes in %s: %w", in.Drive, err)
			}
			all := make([]inDrive, 0, len(res.Answer))
			for _, m := range res.Answer {
				all = append(all, inDrive{Label: m.LabelText, UUID: m.Uuid, Known: m.Uuid != ""})
			}
			slices.SortFunc(all, func(a, b inDrive) int { return cmp.Compare(a.Label, b.Label) })
			out.InDrive, out.PageOut = mcpregistry.Page(all, in.PageIn)

			return nil, out, nil
		}

		all, err := r.tapes(ctx, in.Pool)
		if err != nil {
			return nil, mediaListOut{}, err
		}
		out.Tapes, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type contentIn struct {
		Label      string `json:"label,omitempty"       jsonschema:"one tape's alone"`
		MediaSet   string `json:"media_set,omitempty"   jsonschema:"one media set's alone, by its UUID"`
		Pool       string `json:"pool,omitempty"        jsonschema:"one media pool's alone"`
		BackupType string `json:"backup_type,omitempty" jsonschema:"vm, ct or host"`
		BackupID   string `json:"backup_id,omitempty"   jsonschema:"one group's alone, with backup_type"`
		mcpregistry.PageIn
	}
	type onTape struct {
		Backup       string `json:"backup"         jsonschema:"the backup, as type/id/time after ns/ and its namespace if it has one, which tape_restore takes after its datastore and a colon"`
		Datastore    string `json:"datastore"      jsonschema:"the datastore it was written from"`
		Label        string `json:"label"          jsonschema:"the tape it is on"`
		MediaSet     string `json:"media_set"`
		MediaSetUUID string `json:"media_set_uuid" jsonschema:"which tape_restore takes"`
		SeqNr        int    `json:"seq_nr"         jsonschema:"where its tape comes in the media set"`
	}
	type contentOut struct {
		Backups []onTape `json:"backups" jsonschema:"the backups on tape, newest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tape_media_content",
		Description: "List the backups written to tape, as the server's catalog has them: each with the tape and media set it is on, newest first. Narrow it to a tape, a media set, a pool or one group. tape_restore reads them back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in contentIn) (*mcp.CallToolResult, contentOut, error) {
		res, err := r.pbs.GetTapeMediaContent(ctx, pbs.GetTapeMediaContentOptions{LabelText: in.Label, MediaSet: in.MediaSet, Pool: in.Pool, BackupType: in.BackupType, BackupId: in.BackupID})
		if err != nil {
			return nil, contentOut{}, fmt.Errorf("listing what is on tape: %w", err)
		}
		slices.SortStableFunc(res.Answer, func(a, b pbs.GetTapeMediaContentAnswer) int {
			return cmp.Or(cmp.Compare(b.BackupTime, a.BackupTime), cmp.Compare(a.Snapshot, b.Snapshot))
		})
		all := make([]onTape, 0, len(res.Answer))
		for _, c := range res.Answer {
			all = append(all, onTape{Backup: c.Snapshot, Datastore: c.Store, Label: c.LabelText, MediaSet: c.MediaSetName, MediaSetUUID: c.MediaSetUuid, SeqNr: c.SeqNr})
		}
		out := contentOut{}
		out.Backups, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type controlIn struct {
		Drive   string `json:"drive"              jsonschema:"the drive, as tape_drive_list names it, or a virtual one by its name"`
		Action  string `json:"action"             jsonschema:"load, unload, eject, rewind, clean, inventory (read the labels of every tape in the changer), catalog (read what is on the tape in the drive into the server's catalog) or export (move a tape to the changer's export slot)"`
		Label   string `json:"label,omitempty"    jsonschema:"for load and export, the tape, by label"`
		Slot    int    `json:"slot,omitempty"     jsonschema:"for load, the changer's slot to load from in place of a label; for unload, the slot to put it back in"`
		ReadAll bool   `json:"read_all,omitempty" jsonschema:"for inventory, load and read every tape, not only those the server does not know"`
		Wait    int    `json:"wait,omitempty"     jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun  bool   `json:"dry_run,omitempty"  jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_drive_control",
		Description: "Work a tape drive: load a tape by label or slot, unload, eject, rewind or clean it, read the labels of the tapes in its changer (inventory), read what the tape in it holds into the server's catalog (catalog), or move a tape to the changer's export slot. Each is a task the tool waits for. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in controlIn) (*mcp.CallToolResult, taskOut, error) {
		done, ok := driveActions[in.Action]
		switch {
		case in.Drive == "" || !ok:
			return nil, taskOut{}, fmt.Errorf("drive and action are required: a drive, and one of %s", orList(slices.Sorted(maps.Keys(driveActions))))
		case in.Action == "load" && in.Label == "" && in.Slot == 0:
			return nil, taskOut{}, errors.New("load takes label, the tape to load, or slot, the changer's slot to load from")
		case in.Action == "export" && in.Label == "":
			return nil, taskOut{}, errors.New("export takes label, the tape to move to the export slot")
		}

		what := done + " " + in.Drive
		if in.Label != "" && (in.Action == "load" || in.Action == "export") {
			what = strings.Replace(done, "a tape", in.Label, 1) + " " + in.Drive
		}
		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.did("would have %s", "", what)

			return nil, out, nil
		}

		// loading from a slot and moving a tape to an export slot are done before they answer, with no task to follow
		switch {
		case in.Action == "load" && in.Label == "":
			if _, err := r.pbs.PostTapeDriveByDriveLoadSlot(ctx, in.Drive, pbs.PostTapeDriveByDriveLoadSlotRequest{SourceSlot: in.Slot}); err != nil {
				return nil, taskOut{}, fmt.Errorf("loading slot %d into %s: %w", in.Slot, in.Drive, err)
			}
			out.did("", "loaded the tape in slot %d into %s", in.Slot, in.Drive)

			return nil, out, nil
		case in.Action == "export":
			res, err := r.pbs.PutTapeDriveByDriveExportMedia(ctx, in.Drive, pbs.PutTapeDriveByDriveExportMediaRequest{LabelText: in.Label})
			if err != nil {
				return nil, taskOut{}, fmt.Errorf("moving %s to an export slot: %w", in.Label, err)
			}
			out.did("", "%s", what)
			if res.Answer != nil {
				out.noted("it is in slot %d", *res.Answer)
			}

			return nil, out, nil
		}

		var upid *string
		var err error
		switch in.Action {
		case "load":
			res, e := r.pbs.PostTapeDriveByDriveLoadMedia(ctx, in.Drive, pbs.PostTapeDriveByDriveLoadMediaRequest{LabelText: in.Label})
			upid, err = res.Answer, e
		case "unload":
			res, e := r.pbs.PostTapeDriveByDriveUnload(ctx, in.Drive, pbs.PostTapeDriveByDriveUnloadRequest{TargetSlot: in.Slot})
			upid, err = res.Answer, e
		case "eject":
			res, e := r.pbs.PostTapeDriveByDriveEjectMedia(ctx, in.Drive)
			upid, err = res.Answer, e
		case "rewind":
			res, e := r.pbs.PostTapeDriveByDriveRewind(ctx, in.Drive)
			upid, err = res.Answer, e
		case "clean":
			res, e := r.pbs.PutTapeDriveByDriveClean(ctx, in.Drive)
			upid, err = res.Answer, e
		case "inventory":
			res, e := r.pbs.PutTapeDriveByDriveInventory(ctx, in.Drive, pbs.PutTapeDriveByDriveInventoryRequest{ReadAllLabels: new(in.ReadAll)})
			upid, err = res.Answer, e
		default:
			res, e := r.pbs.PostTapeDriveByDriveCatalog(ctx, in.Drive, pbs.PostTapeDriveByDriveCatalogRequest{Force: new(true)})
			upid, err = res.Answer, e
		}
		if out.Task, err = r.followed(ctx, &out.changed, in.Action+" on "+in.Drive, upid, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		if out.Task.Status == running {
			out.did("", "started: %s", what)
		} else {
			out.did("", "%s", what)
		}

		return nil, out, nil
	})

	type labelIn struct {
		Drive    string `json:"drive"              jsonschema:"the drive the tape is in"`
		Label    string `json:"label,omitempty"    jsonschema:"the label to write on the tape in the drive"`
		Barcodes bool   `json:"barcodes,omitempty" jsonschema:"in place of label, label every new tape in the drive's changer with its barcode"`
		Pool     string `json:"pool,omitempty"     jsonschema:"the media pool to put it in; none unless given, and a tape backup takes it into its pool when it needs one"`
		Wait     int    `json:"wait,omitempty"     jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun   bool   `json:"dry_run,omitempty"  jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_label",
		Description: "Label a new tape so the server can use it: the tape in a drive with a label given, or with barcodes every new tape in its changer by its barcode, and put into a media pool. A tape that has a label already is refused: tape_format erases one. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in labelIn) (*mcp.CallToolResult, taskOut, error) {
		if in.Drive == "" || (in.Label == "") == !in.Barcodes {
			return nil, taskOut{}, errors.New("drive is required, and one of label, the label to write, or barcodes, to label every new tape by its barcode")
		}
		if in.Label != "" {
			if _, err := r.tapeLabelled(ctx, in.Label); err == nil {
				return nil, taskOut{}, fmt.Errorf("there is a tape labelled %s already: tape_media_list gives it", in.Label)
			}
		}

		what := fmt.Sprintf("labelled the tape in %s %s", in.Drive, in.Label)
		if in.Barcodes {
			what = fmt.Sprintf("labelled each new tape in the changer of %s with its barcode", in.Drive)
		}
		if in.Pool != "" {
			what += ", in the pool " + in.Pool
		}
		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.did("would have %s", "", what)

			return nil, out, nil
		}

		var upid *string
		var err error
		if in.Barcodes {
			res, e := r.pbs.PostTapeDriveByDriveBarcodeLabelMedia(ctx, in.Drive, pbs.PostTapeDriveByDriveBarcodeLabelMediaRequest{Pool: in.Pool})
			upid, err = res.Answer, e
		} else {
			res, e := r.pbs.PostTapeDriveByDriveLabelMedia(ctx, in.Drive, pbs.PostTapeDriveByDriveLabelMediaRequest{LabelText: in.Label, Pool: in.Pool})
			upid, err = res.Answer, e
		}
		if out.Task, err = r.followed(ctx, &out.changed, "labelling the tape in "+in.Drive, upid, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		out.did("", "%s", what)

		return nil, out, nil
	})

	type formatIn struct {
		Drive   string `json:"drive"             jsonschema:"the drive the tape is in"`
		Label   string `json:"label,omitempty"   jsonschema:"the label the tape in the drive is expected to have: one with another is left alone"`
		Full    bool   `json:"full,omitempty"    jsonschema:"write over the whole tape, which takes hours on a real one; without it the tape is only marked empty, which is quick, and a virtual drive does only that"`
		Wait    int    `json:"wait,omitempty"    jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"erase it: without this nothing is erased, and the answer says what would go"`
	}
	type formatOut struct {
		removal
		Task *task `json:"task,omitempty" jsonschema:"the task that erased it"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "tape_format",
		Description: "Erase the tape in a drive, label and all, so it can be labelled again. What was on it can no longer be restored. With label, a tape with another label is left alone. Without confirm it says what would go and erases nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in formatIn) (*mcp.CallToolResult, formatOut, error) {
		if in.Drive == "" {
			return nil, formatOut{}, errors.New("drive is required: the drive the tape is in")
		}
		// the tape in the drive is read first, so what would go is that tape and not the one asked for
		res, err := r.pbs.GetTapeDriveByDriveReadLabel(ctx, in.Drive)
		out := formatOut{}
		switch {
		case err != nil && strings.Contains(err.Error(), "no label"):
			out.goes("the tape in %s, which has no label", in.Drive)
		case err != nil:
			return nil, formatOut{}, fmt.Errorf("reading the tape in %s: %w", in.Drive, err)
		case res.Answer == nil:
			return nil, formatOut{}, fmt.Errorf("the server did not say what tape is in %s", in.Drive)
		case in.Label != "" && res.Answer.LabelText != in.Label:
			return nil, formatOut{}, fmt.Errorf("the tape in %s is %s, not %s: nothing was erased", in.Drive, res.Answer.LabelText, in.Label)
		case res.Answer.MediaSetUuid != "":
			out.goes("the tape %s in %s, part %d of a media set of the pool %s: backups on it can no longer be restored from it", res.Answer.LabelText, in.Drive, res.Answer.SeqNr+1, res.Answer.Pool)
		default:
			out.goes("the tape %s in %s, which holds no media set", res.Answer.LabelText, in.Drive)
		}
		if !in.Confirm {
			out.Note = "nothing was erased: call again with confirm to erase it"

			return nil, out, nil
		}

		erased, err := r.pbs.PostTapeDriveByDriveFormatMedia(ctx, in.Drive, pbs.PostTapeDriveByDriveFormatMediaRequest{LabelText: in.Label, Fast: new(!in.Full)})
		var c changed
		if out.Task, err = r.followed(ctx, &c, "erasing the tape in "+in.Drive, erased.Answer, err, in.Wait); err != nil {
			return nil, formatOut{}, err
		}
		out.done()
		out.Note = c.Note

		return nil, out, nil
	})

	type tapeBackupIn struct {
		Datastore      string   `json:"datastore"                  jsonschema:"the datastore to write to tape"`
		Pool           string   `json:"pool"                       jsonschema:"the media pool whose tapes to write to, as tape_pool_list names it"`
		Drive          string   `json:"drive"                      jsonschema:"the drive to write with"`
		Namespace      string   `json:"namespace,omitempty"        jsonschema:"one namespace of it, and those under it; the whole datastore unless given"`
		MaxDepth       *int     `json:"max_depth,omitempty"        jsonschema:"how many levels of namespaces under it to write too: 0 for none; every level unless given"`
		Groups         []string `json:"groups,omitempty"           jsonschema:"which groups alone: type:vm, group:vm/100, or regex: and a pattern"`
		LatestOnly     bool     `json:"latest_only,omitempty"      jsonschema:"write only each group's newest backup"`
		Eject          bool     `json:"eject,omitempty"            jsonschema:"eject the tape once done"`
		ExportMediaSet bool     `json:"export_media_set,omitempty" jsonschema:"move the media set's tapes to the changer's export slots once done"`
		NewMediaSet    bool     `json:"new_media_set,omitempty"    jsonschema:"start a new media set, whatever the pool's allocation says"`
		Wait           int      `json:"wait,omitempty"             jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun         bool     `json:"dry_run,omitempty"          jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_backup",
		Description: "Write a datastore's backups to tape once, by hand: to a media pool's tapes, with a drive. Backups the pool's media set has already are not written again. tape_backup_job_run runs a tape backup job by its own settings. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tapeBackupIn) (*mcp.CallToolResult, taskOut, error) {
		if in.Datastore == "" || in.Pool == "" || in.Drive == "" {
			return nil, taskOut{}, errors.New("datastore, pool and drive are required: what to write, to which pool's tapes, with which drive")
		}
		what := fmt.Sprintf("wrote %s to the tapes of %s with %s", inNamespace(in.Datastore, in.Namespace), in.Pool, in.Drive)
		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.did("would have %s", "", what)

			return nil, out, nil
		}

		res, err := r.pbs.PostTapeBackup(ctx, pbs.PostTapeBackupRequest{Store: in.Datastore, Pool: in.Pool, Drive: in.Drive, Ns: in.Namespace, MaxDepth: in.MaxDepth, GroupFilter: in.Groups, LatestOnly: new(in.LatestOnly), EjectMedia: new(in.Eject), ExportMediaSet: new(in.ExportMediaSet), ForceMediaSet: new(in.NewMediaSet)})
		if out.Task, err = r.followed(ctx, &out.changed, "writing to tape", res.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		if out.Task.Status == running {
			out.did("", "started: %s", what)
		} else {
			out.did("", "%s", what)
		}

		return nil, out, nil
	})

	type tapeJobIn struct {
		ID     string `json:"id"                jsonschema:"the job, as tape_backup_job_list names it"`
		Wait   int    `json:"wait,omitempty"    jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be run and run nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_backup_job_run",
		Description: "Run a tape backup job now, as it runs on its schedule: it writes the backups its datastore has, and its pool's media set does not, to tape. dry_run says what would be run.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tapeJobIn) (*mcp.CallToolResult, taskOut, error) {
		res, err := r.pbs.GetTapeBackup(ctx)
		if err != nil {
			return nil, taskOut{}, fmt.Errorf("listing the tape backup jobs: %w", err)
		}
		job, err := found(res.Answer, in.ID, "tape backup job", func(j pbs.GetTapeBackupAnswer) string { return j.Id })
		if err != nil {
			return nil, taskOut{}, err
		}
		what := "the tape backup job " + job.Id
		if job.LastRunState == "" && job.LastRunUpid != "" {
			return nil, taskOut{}, fmt.Errorf("%s is running now, as task %s: task_get follows it", what, job.LastRunUpid)
		}

		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		writes := fmt.Sprintf("%s to the tapes of %s with %s", inNamespace(job.Store, job.Ns), job.Pool, job.Drive)
		if in.DryRun {
			out.did("would run %s, which writes %s", "", what, writes)

			return nil, out, nil
		}
		run, err := r.pbs.PostTapeBackupById(ctx, job.Id)
		if out.Task, err = r.followed(ctx, &out.changed, "running "+what, run.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		if out.Task.Status == running {
			out.did("", "started %s, which writes %s", what, writes)
		} else {
			out.did("", "ran %s, which wrote %s", what, writes)
		}

		return nil, out, nil
	})

	type restoreIn struct {
		MediaSet   string   `json:"media_set"            jsonschema:"the media set to read, by name or UUID, as tape_media_content gives them"`
		Drive      string   `json:"drive"                jsonschema:"the drive to read with"`
		Datastore  string   `json:"datastore"            jsonschema:"the datastore to restore into"`
		Map        []string `json:"map,omitempty"        jsonschema:"datastores to restore into in place of datastore, each as source=target: archive=backups"`
		Backups    []string `json:"backups,omitempty"    jsonschema:"only these backups, each as its datastore, a colon, and type/id/time: archive:vm/100/2026-12-21T11:56:15Z"`
		Namespaces []string `json:"namespaces,omitempty" jsonschema:"only these namespaces, each as store=a,source=b,target=c and max-depth=n if wanted"`
		Owner      string   `json:"owner,omitempty"      jsonschema:"who owns the restored backups; the token this MCP server uses unless given"`
		Wait       int      `json:"wait,omitempty"       jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun     bool     `json:"dry_run,omitempty"    jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_restore",
		Description: "Read backups back from a media set's tapes into a datastore: all of them, or some backups or namespaces alone. The tapes must be where the drive or its changer can load them. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in restoreIn) (*mcp.CallToolResult, taskOut, error) {
		if in.MediaSet == "" || in.Drive == "" || (in.Datastore == "" && len(in.Map) == 0) {
			return nil, taskOut{}, errors.New("media_set, drive and datastore are required: what to read, with which drive, and where to put it")
		}
		sets, err := r.pbs.GetTapeMediaMediaSets(ctx)
		if err != nil {
			return nil, taskOut{}, fmt.Errorf("listing the media sets: %w", err)
		}
		i := slices.IndexFunc(sets.Answer, func(s pbs.GetTapeMediaMediaSetsAnswer) bool {
			return s.MediaSetUuid == in.MediaSet || s.MediaSetName == in.MediaSet
		})
		if i < 0 {
			names := make([]string, 0, len(sets.Answer))
			for _, s := range sets.Answer {
				names = append(names, s.MediaSetName)
			}

			return nil, taskOut{}, fmt.Errorf("there is no media set %q: there are %s", in.MediaSet, orList(names))
		}
		set := sets.Answer[i]

		into := strings.Join(slices.DeleteFunc(append(slices.Clone(in.Map), in.Datastore), func(s string) bool { return s == "" }), ",")
		what := fmt.Sprintf("restored from the media set %s into %s", set.MediaSetName, into)
		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.did("would have %s", "", what)

			return nil, out, nil
		}

		res, err := r.pbs.PostTapeRestore(ctx, pbs.PostTapeRestoreRequest{MediaSet: set.MediaSetUuid, Drive: in.Drive, Store: into, Snapshots: in.Backups, Namespaces: in.Namespaces, Owner: in.Owner})
		if out.Task, err = r.followed(ctx, &out.changed, "restoring from tape", res.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		if out.Task.Status == running {
			out.did("", "started: %s", what)
		} else {
			out.did("", "%s", what)
		}

		return nil, out, nil
	})

	type mediaUpdateIn struct {
		Label  string  `json:"label"             jsonschema:"the tape, by label"`
		Status *string `json:"status,omitempty"  jsonschema:"full, damaged or retired, which keeps it from being written to; \"\" to clear what was set by hand"`
		Vault  *string `json:"vault,omitempty"   jsonschema:"the vault it has been taken to, by any name; \"\" once it is back on site"`
		DryRun bool    `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_media_update",
		Description: "Mark a tape full, damaged or retired so it is no longer written to, or clear that; or say it has been taken to a vault, or brought back. Only what is given changes. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mediaUpdateIn) (*mcp.CallToolResult, changed, error) {
		if in.Status == nil && in.Vault == nil {
			return nil, changed{}, errors.New("give status, vault or both: there is nothing else to change")
		}
		if in.Status != nil && !slices.Contains([]string{"", "full", "damaged", "retired"}, *in.Status) {
			return nil, changed{}, fmt.Errorf("status is full, damaged, retired or \"\" to clear it, not %q", *in.Status)
		}
		t, err := r.tapeLabelled(ctx, in.Label)
		if err != nil {
			return nil, changed{}, err
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		was := strings.TrimPrefix(t.Location, "vault-")
		if !strings.HasPrefix(t.Location, "vault-") {
			was = ""
		}
		// what is asked, "" when it is not; whether it is asked at all is whether its pointer is set
		status, vault := pointer.From(in.Status), pointer.From(in.Vault)
		setStatus := in.Status != nil && status != t.Status && (status != "" || t.Status != "writable")
		move := in.Vault != nil && vault != was
		if setStatus {
			out.did("would mark %s %s", "marked %s %s", in.Label, orNothing(status, "as its use says, not by hand"))
		}
		if move {
			where := "back on site"
			if vault != "" {
				where = "in the vault " + vault
			}
			out.did("would note %s as %s", "noted %s as %s", in.Label, where)
		}
		if len(out.Changes) == 0 {
			out.noted("%s is as asked already", in.Label)
		}
		if in.DryRun || len(out.Changes) == 0 {
			return nil, out, nil
		}

		if setStatus {
			if _, err := r.pbs.PostTapeMediaListByUuidStatus(ctx, t.UUID, pbs.PostTapeMediaListByUuidStatusRequest{Status: status}); err != nil {
				return nil, changed{}, fmt.Errorf("%s was not marked: %w", in.Label, err)
			}
		}
		if move {
			if _, err := r.pbs.PostTapeMediaMove(ctx, pbs.PostTapeMediaMoveRequest{LabelText: in.Label, VaultName: vault}); err != nil {
				return nil, changed{}, fmt.Errorf("%s was not moved: %w", in.Label, err)
			}
		}

		return nil, out, nil
	})

	type mediaDeleteIn struct {
		Label   string `json:"label"             jsonschema:"the tape, by label"`
		Force   bool   `json:"force,omitempty"   jsonschema:"remove it even though it holds part of a media set"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "tape_media_delete",
		Description: "Make the server forget a tape, such as one lost or destroyed: it and its catalog go from the server, and nothing on the tape itself changes. One that holds part of a media set needs force. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mediaDeleteIn) (*mcp.CallToolResult, removal, error) {
		t, err := r.tapeLabelled(ctx, in.Label)
		if err != nil {
			return nil, removal{}, err
		}
		if t.MediaSet != "" && !in.Force {
			return nil, removal{}, fmt.Errorf("%s holds part %d of the media set %s: give force to forget it all the same", in.Label, t.SeqNr+1, t.MediaSet)
		}

		out := removal{}
		out.goes("the tape %s, as the server knows it, and its catalog", in.Label)
		if t.MediaSet != "" {
			content, err := r.pbs.GetTapeMediaContent(ctx, pbs.GetTapeMediaContentOptions{LabelText: in.Label})
			if err != nil {
				return nil, removal{}, fmt.Errorf("listing what is on %s: %w", in.Label, err)
			}
			out.goes("what the server knows of the %d backups on it, in the media set %s", len(content.Answer), t.MediaSet)
		}
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.GetTapeMediaDestroy(ctx, pbs.GetTapeMediaDestroyOptions{LabelText: in.Label, Force: new(in.Force)}); err != nil {
			return nil, removal{}, fmt.Errorf("%s was not removed: %w", in.Label, err)
		}
		out.done()

		return nil, out, nil
	})

	registerTapeKeyTools(r)
}

// tapeKey is one key tapes are encrypted with.
type tapeKey struct {
	Fingerprint string   `json:"fingerprint"     jsonschema:"what a media pool's encrypt setting takes"`
	Hint        string   `json:"hint,omitempty"  jsonschema:"what reminds of its password"`
	Created     string   `json:"created"         jsonschema:"when it was made, in RFC 3339"`
	Pools       []string `json:"pools,omitempty" jsonschema:"the media pools that encrypt with it"`
}

func registerTapeKeyTools(r *registry) {
	keys := func(ctx context.Context) ([]tapeKey, error) {
		res, err := r.pbs.GetConfigTapeEncryptionKeys(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing the tape keys: %w", err)
		}
		pools, err := r.pbs.GetConfigMediaPool(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing the media pools: %w", err)
		}
		all := make([]tapeKey, 0, len(res.Answer))
		for _, k := range res.Answer {
			key := tapeKey{Fingerprint: k.Fingerprint, Hint: k.Hint, Created: unix(k.Created)}
			for _, p := range pools.Answer {
				if p.Encrypt == k.Fingerprint {
					key.Pools = append(key.Pools, p.Name)
				}
			}
			all = append(all, key)
		}
		slices.SortFunc(all, func(a, b tapeKey) int { return cmp.Compare(a.Created, b.Created) })

		return all, nil
	}
	named := func(ctx context.Context, fingerprint string) (tapeKey, error) {
		all, err := keys(ctx)
		if err != nil {
			return tapeKey{}, err
		}
		for _, k := range all {
			if strings.EqualFold(k.Fingerprint, fingerprint) {
				return k, nil
			}
		}

		return tapeKey{}, fmt.Errorf("there is no tape key %q: tape_key_list gives those there are", fingerprint)
	}

	type keyListOut struct {
		Keys []tapeKey `json:"keys" jsonschema:"the keys, oldest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tape_key_list",
		Description: "List the keys tapes are encrypted with: each one's fingerprint, its password's hint, and the media pools that use it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, keyListOut, error) {
		all, err := keys(ctx)
		if err != nil {
			return nil, keyListOut{}, err
		}
		out := keyListOut{}
		out.Keys, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type keyCreateIn struct {
		PasswordFile string `json:"password_file"      jsonschema:"the key's password: a file holding it, on the machine this MCP server runs on, read there and sent to the server alone"`
		Hint         string `json:"hint"               jsonschema:"what reminds of the password, which the server shows: never the password itself"`
		KeyFile      string `json:"key_file,omitempty" jsonschema:"a key made elsewhere to give the server in place of making a new one, as a file on the machine this MCP server runs on"`
		DryRun       bool   `json:"dry_run,omitempty"  jsonschema:"say what would be made, and make nothing"`
	}
	type keyCreateOut struct {
		changed
		Fingerprint string `json:"fingerprint,omitempty" jsonschema:"the new key's, which a media pool's encrypt setting takes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_key_create",
		Description: "Make a key to encrypt tapes with, behind a password, or give the server one made elsewhere. A media pool then encrypts with it once its encrypt setting is the fingerprint the answer gives. Without the password the tapes cannot be read on another server. dry_run says what would be made.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyCreateIn) (*mcp.CallToolResult, keyCreateOut, error) {
		pw, err := password("password_file", in.PasswordFile)
		if err != nil {
			return nil, keyCreateOut{}, err
		}
		if strings.TrimSpace(in.Hint) == "" {
			return nil, keyCreateOut{}, errors.New("hint is required: what reminds of the password, never the password itself")
		}
		if strings.Contains(in.Hint, pw) {
			return nil, keyCreateOut{}, errors.New("the hint has the password in it: the server shows the hint to anyone who may see the keys")
		}
		key := ""
		if in.KeyFile != "" {
			var text []byte
			if text, err = os.ReadFile(filepath.Clean(in.KeyFile)); err != nil {
				return nil, keyCreateOut{}, fmt.Errorf("reading key_file: %w", err)
			}
			key = strings.TrimSpace(string(text))
		}

		out := keyCreateOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would make a tape key, with the hint %q", "made a tape key, with the hint %q", in.Hint)
		if in.DryRun {
			return nil, out, nil
		}
		res, err := r.pbs.PostConfigTapeEncryptionKeys(ctx, pbs.PostConfigTapeEncryptionKeysRequest{Password: pw, Hint: in.Hint, Key: key})
		if err != nil {
			return nil, keyCreateOut{}, fmt.Errorf("the tape key was not made: %w", err)
		}
		if res.Answer != nil {
			out.Fingerprint = *res.Answer
		}

		return nil, out, nil
	})

	type keyUpdateIn struct {
		Fingerprint     string `json:"fingerprint"       jsonschema:"the key, as tape_key_list gives it"`
		PasswordFile    string `json:"password_file"     jsonschema:"its password now: a file holding it, on the machine this MCP server runs on"`
		NewPasswordFile string `json:"new_password_file" jsonschema:"its new password, in a file the same way"`
		Hint            string `json:"hint"              jsonschema:"what reminds of the new password"`
		DryRun          bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_key_update",
		Description: "Give a tape key a new password and hint. Tapes written with it stay as they are: the key itself does not change. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyUpdateIn) (*mcp.CallToolResult, changed, error) {
		k, err := named(ctx, in.Fingerprint)
		if err != nil {
			return nil, changed{}, err
		}
		was, err := password("password_file", in.PasswordFile)
		if err != nil {
			return nil, changed{}, err
		}
		pw, err := password("new_password_file", in.NewPasswordFile)
		if err != nil {
			return nil, changed{}, err
		}
		if strings.TrimSpace(in.Hint) == "" || strings.Contains(in.Hint, pw) {
			return nil, changed{}, errors.New("hint is required, and must not have the password in it: the server shows it to anyone who may see the keys")
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		out.did("would give the tape key %s a new password, with the hint %q", "gave the tape key %s a new password, with the hint %q", k.Fingerprint, in.Hint)
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PutConfigTapeEncryptionKeysByFingerprint(ctx, k.Fingerprint, pbs.PutConfigTapeEncryptionKeysByFingerprintRequest{Password: was, NewPassword: pw, Hint: in.Hint}); err != nil {
			return nil, changed{}, fmt.Errorf("the tape key's password was not changed: %w", err)
		}

		return nil, out, nil
	})

	type keyRestoreIn struct {
		Drive        string `json:"drive"         jsonschema:"the drive with an encrypted tape in it"`
		PasswordFile string `json:"password_file" jsonschema:"the key's password: a file holding it, on the machine this MCP server runs on"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tape_key_restore",
		Description: "Read a tape key back from the encrypted tape in a drive, which keeps a copy of its key behind its password: how tapes from a lost server are read on a new one. The answer says the fingerprint it found.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyRestoreIn) (*mcp.CallToolResult, changed, error) {
		pw, err := password("password_file", in.PasswordFile)
		if err != nil {
			return nil, changed{}, err
		}
		if in.Drive == "" {
			return nil, changed{}, errors.New("drive is required: the drive with the encrypted tape in it")
		}
		// the tape's label says which key it was written with, so a tape without one, or with one the server has, is not read for nothing
		label, err := r.pbs.GetTapeDriveByDriveReadLabel(ctx, in.Drive)
		if err != nil {
			return nil, changed{}, fmt.Errorf("no tape could be read in %s: %w", in.Drive, err)
		}
		fp := strings.ToUpper(label.Answer.EncryptionKeyFingerprint)
		if fp == "" {
			return nil, changed{}, fmt.Errorf("the tape in %s, %s, was written without a key: there is none on it to read back", in.Drive, label.Answer.LabelText)
		}
		have, err := keys(ctx)
		if err != nil {
			return nil, changed{}, err
		}

		out := changed{Changes: []string{}}
		if slices.ContainsFunc(have, func(k tapeKey) bool { return strings.EqualFold(k.Fingerprint, fp) }) {
			out.noted("the server has the key %s already", fp)

			return nil, out, nil
		}
		if _, err := r.pbs.PostTapeDriveByDriveRestoreKey(ctx, in.Drive, pbs.PostTapeDriveByDriveRestoreKeyRequest{Password: pw}); err != nil {
			return nil, changed{}, fmt.Errorf("the key %s was not read from the tape in %s: %w", fp, in.Drive, err)
		}
		out.did("", "read the tape key %s from the tape in %s", fp, in.Drive)

		return nil, out, nil
	})

	type keyDeleteIn struct {
		Fingerprint string `json:"fingerprint"       jsonschema:"the key, as tape_key_list gives it"`
		Confirm     bool   `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "tape_key_delete",
		Description: "Remove a tape key from the server. Tapes written with it can be read again only by restoring the key from one of them with its password, by tape_key_restore. A key a media pool uses is refused. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyDeleteIn) (*mcp.CallToolResult, removal, error) {
		k, err := named(ctx, in.Fingerprint)
		if err != nil {
			return nil, removal{}, err
		}
		if len(k.Pools) > 0 {
			return nil, removal{}, fmt.Errorf("the media pools %s encrypt with the tape key %s: give them another first", strings.Join(k.Pools, ", "), k.Fingerprint)
		}

		out := removal{}
		out.goes("the tape key %s (%s): its tapes can be read again only with tape_key_restore and its password", k.Fingerprint, k.Hint)
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.DeleteConfigTapeEncryptionKeysByFingerprint(ctx, k.Fingerprint); err != nil {
			return nil, removal{}, fmt.Errorf("the tape key was not removed: %w", err)
		}
		out.done()

		return nil, out, nil
	})
}
