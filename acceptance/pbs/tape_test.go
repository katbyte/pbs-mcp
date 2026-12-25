//go:build acceptance

package pbs_test

// Tapes in the test server's virtual drive: the blank one labelled into a pool of its own, written to by a backup and a backup job, read back into a
// datastore, worked in its drive, marked and moved, then erased and forgotten, so the next run finds it blank again. What only a real LTO drive does,
// and reading a key from a tape, which a virtual drive cannot encrypt, are refused.

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

//nolint:paralleltest // the sweep lists the tapes and what is on them
func TestATapeIsWrittenAndReadBack(t *testing.T) {
	c := admin(t)
	ctx := t.Context()
	cleanup := context.WithoutCancel(ctx)

	const drive, tape, pool, job, restored = testenv.TapeDrive, "vt0001", "sdk-tapes", "sdk-tape-run", "sdk-restored"
	// a task the drive runs, which must end OK
	task := func(what string, upid *string, err error) {
		t.Helper()

		if err != nil || upid == nil {
			t.Fatalf("%s started no task: %v", what, err)
		}
		if end := endOf(ctx, t, c, *upid); !strings.Contains(end, "TASK OK") {
			t.Fatalf("%s ended %q", what, end)
		}
	}

	if _, err := c.PostConfigMediaPool(ctx, pbs.PostConfigMediaPoolRequest{Name: pool, Comment: madeBy}); err != nil {
		t.Fatal(err)
	}
	// erased, forgotten and taken out of the drive, then its pool removed: the next run finds the tape blank
	t.Cleanup(func() {
		if res, err := c.PostTapeDriveByDriveLoadMedia(cleanup, drive, pbs.PostTapeDriveByDriveLoadMediaRequest{LabelText: tape}); err == nil && res.Answer != nil {
			endOf(cleanup, t, c, *res.Answer)
		}
		if res, err := c.PostTapeDriveByDriveFormatMedia(cleanup, drive, pbs.PostTapeDriveByDriveFormatMediaRequest{Fast: new(true)}); err == nil && res.Answer != nil {
			endOf(cleanup, t, c, *res.Answer)
		}
		_, _ = c.GetTapeMediaDestroy(cleanup, pbs.GetTapeMediaDestroyOptions{LabelText: tape, Force: new(true)})
		if res, err := c.PostTapeDriveByDriveUnload(cleanup, drive, pbs.PostTapeDriveByDriveUnloadRequest{}); err == nil && res.Answer != nil {
			endOf(cleanup, t, c, *res.Answer)
		}
		_, _ = c.DeleteConfigTapeBackupJobById(cleanup, job)
		if _, err := c.DeleteConfigMediaPoolByName(cleanup, pool); err != nil {
			t.Errorf("removing the pool: %v", err)
		}
		_, _ = c.DeleteAdminDatastoreByStoreNamespace(cleanup, testenv.Archive, pbs.DeleteAdminDatastoreByStoreNamespaceOptions{Ns: restored, DeleteGroups: new(true)})
	})

	// the drive's calls, and what only an LTO drive answers
	if _, err := c.GetTapeDriveByDrive(ctx, drive); err != nil {
		t.Errorf("the drive's calls: %v", err)
	}
	for what, call := range map[string]func() error{
		"its state":          func() error { return errOf(c.GetTapeDriveByDriveStatus(ctx, drive)) },
		"its tape's memory":  func() error { return errOf(c.GetTapeDriveByDriveCartridgeMemory(ctx, drive)) },
		"its tape's figures": func() error { return errOf(c.GetTapeDriveByDriveVolumeStatistics(ctx, drive)) },
	} {
		refused(t, "a virtual drive's "+what, call(), "got unexpected type 'virtual'")
	}
	refused(t, "the label in an empty drive", errOf(c.GetTapeDriveByDriveReadLabel(ctx, drive)), "drive is empty")

	// the blank tape, loaded and labelled into the pool; then the drive's inventory, which a blank tape would break
	in, err := c.GetTapeDriveByDriveInventory(ctx, drive)
	if err != nil || !slices.ContainsFunc(in.Answer, func(a pbs.GetTapeDriveByDriveInventoryAnswer) bool { return a.LabelText == tape && a.Uuid == "" }) {
		t.Fatalf("the drive's tapes, %s among them unknown: %+v, %v", tape, in.Answer, err)
	}
	load, err := c.PostTapeDriveByDriveLoadMedia(ctx, drive, pbs.PostTapeDriveByDriveLoadMediaRequest{LabelText: tape})
	task("loading the tape", load.Answer, err)
	label, err := c.PostTapeDriveByDriveLabelMedia(ctx, drive, pbs.PostTapeDriveByDriveLabelMediaRequest{LabelText: tape, Pool: pool})
	task("labelling the tape", label.Answer, err)
	if read, err := c.GetTapeDriveByDriveReadLabel(ctx, drive); err != nil || read.Answer == nil || read.Answer.LabelText != tape || read.Answer.Pool != pool {
		t.Errorf("the label read back: %v", err)
	}
	inventory, err := c.PutTapeDriveByDriveInventory(ctx, drive, pbs.PutTapeDriveByDriveInventoryRequest{})
	task("taking the drive's inventory", inventory.Answer, err)
	// with no blank tape left, labelling by barcode has none to label
	barcodes, err := c.PostTapeDriveByDriveBarcodeLabelMedia(ctx, drive, pbs.PostTapeDriveByDriveBarcodeLabelMediaRequest{Pool: pool})
	task("labelling by barcode", barcodes.Answer, err)

	// written to by a backup and by a job
	backup, err := c.PostTapeBackup(ctx, pbs.PostTapeBackupRequest{Store: testenv.Backups, Pool: pool, Drive: drive, Ns: testenv.Lab, MaxDepth: new(int64(0))})
	task("a backup to tape", backup.Answer, err)
	if _, err := c.PostConfigTapeBackupJob(ctx, pbs.PostConfigTapeBackupJobRequest{Id: job, Store: testenv.Backups, Pool: pool, Drive: drive, Ns: testenv.Lab, Comment: madeBy}); err != nil {
		t.Fatal(err)
	}
	run, err := c.PostTapeBackupById(ctx, job)
	task("a tape backup job", run.Answer, err)

	media, err := c.GetTapeMediaList(ctx, pbs.GetTapeMediaListOptions{Pool: pool})
	if err != nil || len(media.Answer) != 1 || media.Answer[0].MediaSetUuid == "" {
		t.Fatalf("the pool's tape after the backups: %+v, %v", media.Answer, err)
	}
	uuid, set := media.Answer[0].Uuid, media.Answer[0].MediaSetUuid
	if _, err := c.GetTapeMediaListByUuid(ctx, uuid); err != nil {
		t.Errorf("the tape's calls: %v", err)
	}

	// read back into a namespace of the archive
	if _, err := c.PostAdminDatastoreByStoreNamespace(ctx, testenv.Archive, pbs.PostAdminDatastoreByStoreNamespaceRequest{Name: restored}); err != nil {
		t.Fatal(err)
	}
	restore, err := c.PostTapeRestore(ctx, pbs.PostTapeRestoreRequest{Drive: drive, MediaSet: set, Store: testenv.Backups + "=" + testenv.Archive, Namespaces: []string{"store=" + testenv.Backups + ",source=" + testenv.Lab + ",target=" + restored + ",max-depth=0"}})
	task("restoring from tape", restore.Answer, err)
	if groups, err := c.GetAdminDatastoreByStoreGroups(ctx, testenv.Archive, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: restored}); err != nil || len(groups.Answer) == 0 {
		t.Errorf("the backups restored: %+v, %v", groups.Answer, err)
	}

	// worked in its drive
	catalog, err := c.PostTapeDriveByDriveCatalog(ctx, drive, pbs.PostTapeDriveByDriveCatalogRequest{Force: new(true)})
	task("reading the tape's catalog", catalog.Answer, err)
	rewind, err := c.PostTapeDriveByDriveRewind(ctx, drive)
	task("rewinding", rewind.Answer, err)
	clean, err := c.PutTapeDriveByDriveClean(ctx, drive)
	task("cleaning the drive", clean.Answer, err)
	eject, err := c.PostTapeDriveByDriveEjectMedia(ctx, drive)
	task("ejecting the tape", eject.Answer, err)
	if _, err := c.PostTapeDriveByDriveLoadSlot(ctx, drive, pbs.PostTapeDriveByDriveLoadSlotRequest{SourceSlot: 1}); err != nil {
		t.Errorf("loading from a slot: %v", err)
	}
	unload, err := c.PostTapeDriveByDriveUnload(ctx, drive, pbs.PostTapeDriveByDriveUnloadRequest{})
	task("unloading", unload.Answer, err)
	refused(t, "taking a tape out of a virtual changer", errOf(c.PutTapeDriveByDriveExportMedia(ctx, drive, pbs.PutTapeDriveByDriveExportMediaRequest{LabelText: tape})), "media export is not implemented")

	// marked full and back, and noted in a vault and back
	for _, status := range []string{"full", ""} {
		if _, err := c.PostTapeMediaListByUuidStatus(ctx, uuid, pbs.PostTapeMediaListByUuidStatusRequest{Status: status}); err != nil {
			t.Errorf("marking the tape %q: %v", status, err)
		}
	}
	// a tape's status read alone is for root@pam, which no token is; the list of tapes gives it
	refused(t, "a tape's status read alone", errOf(c.GetTapeMediaListByUuidStatus(ctx, uuid)), "permission check failed")
	for _, vault := range []string{"sdk-vault", ""} {
		if _, err := c.PostTapeMediaMove(ctx, pbs.PostTapeMediaMoveRequest{LabelText: tape, VaultName: vault}); err != nil {
			t.Errorf("noting the tape in vault %q: %v", vault, err)
		}
	}

	// a tape written with no key has none to read back
	reload, err := c.PostTapeDriveByDriveLoadMedia(ctx, drive, pbs.PostTapeDriveByDriveLoadMediaRequest{LabelText: tape})
	task("loading the tape again", reload.Answer, err)
	refused(t, "reading a key from a tape written with none", errOf(c.PostTapeDriveByDriveRestoreKey(ctx, drive, pbs.PostTapeDriveByDriveRestoreKeyRequest{Password: "made-up-tape-password"})), "key") //nolint:gosec // G101: a made-up password for the test server
}
