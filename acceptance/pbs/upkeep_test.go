//go:build acceptance

package pbs_test

// Looking after backups once taken: notes on a group and a backup, protecting one, giving a group to another owner, pruning and verifying, moving a
// group and a namespace, and removing a backup and a group. Each is done to backups of a namespace of its own, taken for the test.

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

//nolint:paralleltest // the sweep and the exporter's tests list the backups
func TestBackupsAreLookedAfter(t *testing.T) {
	c := admin(t)
	ctx := t.Context()

	const store, ns, host = testenv.Archive, "sdk-upkeep", "sdk-a"
	if _, err := c.PostAdminDatastoreByStoreNamespace(ctx, store, pbs.PostAdminDatastoreByStoreNamespaceRequest{Name: ns}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := c.DeleteAdminDatastoreByStoreNamespace(context.WithoutCancel(ctx), store, pbs.DeleteAdminDatastoreByStoreNamespaceOptions{Ns: ns, DeleteGroups: new(true)}); err != nil {
			t.Errorf("removing the namespace: %v", err)
		}
	})
	// a backup is named by the second it is taken in, so the second waits for the next
	for i := range 2 {
		if i > 0 {
			time.Sleep(time.Second)
		}
		if err := world.Backup(ctx, store, ns, host); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := c.GetAdminDatastoreByStoreSnapshots(ctx, store, pbs.GetAdminDatastoreByStoreSnapshotsOptions{Ns: ns, BackupType: "host", BackupId: host})
	if err != nil || len(listed.Answer) != 2 {
		t.Fatalf("the two backups taken: %+v, %v", listed.Answer, err)
	}
	times := []int64{listed.Answer[0].BackupTime, listed.Answer[1].BackupTime}
	slices.Sort(times)
	oldest, newest := times[0], times[1]

	// notes, on the group and on its newest backup
	if _, err := c.PutAdminDatastoreByStoreGroupNotes(ctx, store, pbs.PutAdminDatastoreByStoreGroupNotesRequest{Ns: ns, BackupType: "host", BackupId: host, Notes: madeBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetAdminDatastoreByStoreGroupNotes(ctx, store, pbs.GetAdminDatastoreByStoreGroupNotesOptions{Ns: ns, BackupType: "host", BackupId: host}); err != nil || got.Answer == nil || *got.Answer != madeBy {
		t.Errorf("the group's notes: %v", err)
	}
	if _, err := c.PutAdminDatastoreByStoreNotes(ctx, store, pbs.PutAdminDatastoreByStoreNotesRequest{Ns: ns, BackupType: "host", BackupId: host, BackupTime: newest, Notes: madeBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetAdminDatastoreByStoreNotes(ctx, store, pbs.GetAdminDatastoreByStoreNotesOptions{Ns: ns, BackupType: "host", BackupId: host, BackupTime: &newest}); err != nil || got.Answer == nil || *got.Answer != madeBy {
		t.Errorf("the backup's notes: %v", err)
	}

	// protected, then not
	for _, protect := range []bool{true, false} {
		if _, err := c.PutAdminDatastoreByStoreProtected(ctx, store, pbs.PutAdminDatastoreByStoreProtectedRequest{Ns: ns, BackupType: "host", BackupId: host, BackupTime: newest, Protected: protect}); err != nil {
			t.Error(err)
		} else if got, err := c.GetAdminDatastoreByStoreProtected(ctx, store, pbs.GetAdminDatastoreByStoreProtectedOptions{Ns: ns, BackupType: "host", BackupId: host, BackupTime: &newest}); err != nil || got.Answer == nil || *got.Answer != protect {
			t.Errorf("protected %t: %v", protect, err)
		}
	}

	// a backup's log, sent by its owner once it is taken and read back as written; a second is refused
	const log = "made by the SDK: the backup's log\n"
	upload := func() error {
		return errOf(c.PostAdminDatastoreByStoreUploadBackupLog(ctx, store, bytes.NewReader(blob([]byte(log))), "application/octet-stream", pbs.PostAdminDatastoreByStoreUploadBackupLogOptions{Ns: ns, BackupType: "host", BackupId: host, BackupTime: &newest}))
	}
	if err := upload(); err != nil {
		t.Errorf("sending the backup's log: %v", err)
	} else if got, err := c.GetAdminDatastoreByStoreDownloadDecoded(ctx, store, pbs.GetAdminDatastoreByStoreDownloadDecodedOptions{Ns: ns, BackupType: "host", BackupId: host, BackupTime: &newest, FileName: "client.log.blob"}); err != nil {
		t.Errorf("reading the log back: %v", err)
	} else {
		text, err := io.ReadAll(got.HttpResponse.Body)
		_ = got.HttpResponse.Body.Close()
		if err != nil || string(text) != log {
			t.Errorf("the log read back = %q, %v", text, err)
		}
	}
	refused(t, "sending a second log", upload(), "already")

	// given to the token backups are taken with
	if _, err := c.PostAdminDatastoreByStoreChangeOwner(ctx, store, pbs.PostAdminDatastoreByStoreChangeOwnerRequest{Ns: ns, BackupType: "host", BackupId: host, NewOwner: testenv.Writer}); err != nil {
		t.Error(err)
	} else if groups, err := c.GetAdminDatastoreByStoreGroups(ctx, store, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: ns}); err != nil || len(groups.Answer) != 1 || groups.Answer[0].Owner != testenv.Writer {
		t.Errorf("the group's owner: %+v, %v", groups.Answer, err)
	}

	// a prune that keeps the newest would remove the oldest; nothing is removed on a dry run
	if got, err := c.PostAdminDatastoreByStorePrune(ctx, store, pbs.PostAdminDatastoreByStorePruneRequest{Ns: ns, BackupType: "host", BackupId: host, KeepLast: 1, DryRun: new(true)}); err != nil {
		t.Error(err)
	} else if kept := slices.IndexFunc(got.Answer, func(p pbs.PostAdminDatastoreByStorePruneAnswer) bool { return p.Keep }); len(got.Answer) != 2 || kept < 0 || got.Answer[kept].BackupTime != newest {
		t.Errorf("a dry prune keeping the newest: %+v", got.Answer)
	}
	if got, err := c.PostAdminDatastoreByStorePruneDatastore(ctx, store, pbs.PostAdminDatastoreByStorePruneDatastoreRequest{Ns: ns, MaxDepth: new(int64(0)), KeepLast: 1, DryRun: new(true)}); err != nil || got.Answer == nil {
		t.Errorf("a dry prune of the namespace started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK OK") {
		t.Errorf("a dry prune of the namespace ended %q", end)
	}

	// verified; stopping the task once it has ended answers OK
	verify, err := c.PostAdminDatastoreByStoreVerify(ctx, store, pbs.PostAdminDatastoreByStoreVerifyRequest{Ns: ns, BackupType: "host", BackupId: host, BackupTime: newest})
	if err != nil || verify.Answer == nil {
		t.Fatalf("verifying the newest backup started no task: %v", err)
	}
	if end := endOf(ctx, t, c, *verify.Answer); !strings.Contains(end, "TASK OK") {
		t.Errorf("verifying the newest backup ended %q", end)
	}
	if _, err := c.DeleteNodesByNodeTasksByUpid(ctx, pbs.Node, *verify.Answer); err != nil {
		t.Errorf("stopping a task that has ended: %v", err)
	}

	// moved into a namespace below, which is moved in turn
	const below, renamed = ns + "/moved", ns + "/renamed"
	if _, err := c.PostAdminDatastoreByStoreNamespace(ctx, store, pbs.PostAdminDatastoreByStoreNamespaceRequest{Parent: ns, Name: "moved"}); err != nil {
		t.Fatal(err)
	}
	if got, err := c.PostAdminDatastoreByStoreMoveGroup(ctx, store, pbs.PostAdminDatastoreByStoreMoveGroupRequest{Ns: ns, BackupType: "host", BackupId: host, TargetNs: below}); err != nil || got.Answer == nil {
		t.Errorf("moving the group started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK OK") {
		t.Errorf("moving the group ended %q", end)
	}
	if got, err := c.PostAdminDatastoreByStoreMoveNamespace(ctx, store, pbs.PostAdminDatastoreByStoreMoveNamespaceRequest{Ns: below, TargetNs: renamed}); err != nil || got.Answer == nil {
		t.Errorf("moving the namespace started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK OK") {
		t.Errorf("moving the namespace ended %q", end)
	}
	if groups, err := c.GetAdminDatastoreByStoreGroups(ctx, store, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: renamed}); err != nil || len(groups.Answer) != 1 || groups.Answer[0].BackupCount != 2 {
		t.Fatalf("the group after both moves: %+v, %v", groups.Answer, err)
	}

	// the oldest backup removed, then the group
	if _, err := c.DeleteAdminDatastoreByStoreSnapshots(ctx, store, pbs.DeleteAdminDatastoreByStoreSnapshotsOptions{Ns: renamed, BackupType: "host", BackupId: host, BackupTime: &oldest}); err != nil {
		t.Error(err)
	} else if left, err := c.GetAdminDatastoreByStoreSnapshots(ctx, store, pbs.GetAdminDatastoreByStoreSnapshotsOptions{Ns: renamed}); err != nil || len(left.Answer) != 1 || left.Answer[0].BackupTime != newest {
		t.Errorf("the backups left: %+v, %v", left.Answer, err)
	}
	if _, err := c.DeleteAdminDatastoreByStoreGroups(ctx, store, pbs.DeleteAdminDatastoreByStoreGroupsOptions{Ns: renamed, BackupType: "host", BackupId: host}); err != nil {
		t.Error(err)
	} else if left, err := c.GetAdminDatastoreByStoreGroups(ctx, store, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: renamed}); err != nil || len(left.Answer) != 0 {
		t.Errorf("the groups left: %+v, %v", left.Answer, err)
	}
}

// A push asks the server it pushes to before it starts, so one to a server that is not there is refused.
func TestAPushToNowhereIsRefused(t *testing.T) {
	t.Parallel()

	refused(t, "a push to a server that is not there", errOf(admin(t).PostPush(t.Context(), pbs.PostPushRequest{Remote: testenv.Offsite, Store: testenv.Backups, RemoteStore: "backups", GroupFilter: []string{"group:host/sdk-none"}})), "client error (Connect)")
}

// blob is data as the backup client stores a file of a backup: a mark saying it is neither compressed nor encrypted, the data's checksum, then the
// data.
func blob(data []byte) []byte {
	out := []byte{66, 171, 56, 7, 190, 131, 112, 161}
	out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(data))

	return append(out, data...)
}
