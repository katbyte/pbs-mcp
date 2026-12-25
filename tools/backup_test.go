package tools

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

const (
	snapshotsCall = "GET /admin/datastore/backups/snapshots"
	protectCall   = "PUT /admin/datastore/backups/protected"
	deleteCall    = "DELETE /admin/datastore/backups/snapshots"
	// vm100 is the lab's vm/100 alone, as the server answers a list of one group
	vm100 = `[{"backup-type":"vm","backup-id":"100","backup-time":1797720242,"comment":"lab-web","owner":"writer@pbs!backup","protected":false,"size":4194304,"files":[{"filename":"index.json.blob","crypt-mode":"none","size":512}]},{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"owner":"writer@pbs!backup","protected":false,"size":4194304,"files":[]}]`
)

// namespace_list leaves out the datastore's top level, which is no namespace, and says how deep each is.
func TestNamespaceListLeavesOutTheTopLevel(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /admin/datastore/backups/namespace", `[{"ns":""},{"ns":"lab/web"},{"ns":"lab","comment":"the lab"}]`)
	s := session(t, srv, Options{Toolsets: []string{"backups"}})
	rows := acctest.Rows(t, s.Call(t, "namespace_list", map[string]any{"datastore": "backups"})["namespaces"], "namespaces")

	if len(rows) != 2 || rows[0]["namespace"] != "lab" || rows[0]["comment"] != "the lab" || acctest.Num(t, rows[0]["depth"], "depth") != 1 || rows[1]["namespace"] != "lab/web" || acctest.Num(t, rows[1]["depth"], "depth") != 2 {
		t.Errorf("namespaces = %v", rows)
	}
	if msg := s.CallErr(t, "namespace_list", map[string]any{"datastore": ""}); !strings.Contains(msg, "datastore is required") {
		t.Errorf("no datastore = %q", msg)
	}
}

// backup_group_list lists one place's groups by kind, and guests by number, as a person would: 99 before 100.
func TestBackupGroupListOrdersGuestsByNumber(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /admin/datastore/backups/groups", `[{"backup-count":2,"backup-id":"100","backup-type":"vm","files":["index.json.blob"],"last-backup":1797720242,"owner":"writer@pbs!backup","comment":"lab-web"},{"backup-count":1,"backup-id":"99","backup-type":"vm","last-backup":1797000000,"owner":"writer@pbs!backup"},{"backup-count":1,"backup-id":"fileserver","backup-type":"host","last-backup":1797900000,"owner":"writer@pbs!backup"},{"backup-count":3,"backup-id":"200","backup-type":"ct","last-backup":1797900000,"owner":"writer@pbs!backup"}]`)
	rows := acctest.Rows(t, session(t, srv, Options{}).Call(t, "backup_group_list", map[string]any{"datastore": "backups", "namespace": "lab"})["groups"], "groups")

	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, acctest.Str(row["backup_type"])+"/"+acctest.Str(row["backup_id"]))
		if row["namespace"] != "lab" || row["datastore"] != "backups" {
			t.Errorf("%v does not say where it is", row)
		}
	}
	if want := []string{"ct/200", "host/fileserver", "vm/99", "vm/100"}; !slices.Equal(names, want) {
		t.Errorf("groups = %v, want %v", names, want)
	}
	if vm := rows[3]; acctest.Num(t, vm["backups"], "backups") != 2 || vm["last_backup"] != "2026-12-19T22:44:02Z" || vm["comment"] != "lab-web" {
		t.Errorf("vm/100 = %v", vm)
	}
	if q := srv.Last("GET /admin/datastore/backups/groups").Query; q.Get("ns") != "lab" {
		t.Errorf("the groups were asked for with %v", q)
	}
}

// backup_snapshot_list lists backups newest first, with what the last verify found, whether each is protected, and whether it is encrypted.
func TestBackupSnapshotListSaysWhatEachBackupIs(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer(snapshotsCall, snapshotsAnswer)
	s := session(t, srv, Options{})
	rows := acctest.Rows(t, s.Call(t, "backup_snapshot_list", map[string]any{"datastore": "backups", "namespace": "lab", "backup_type": "vm"})["backups"], "backups")

	if len(rows) != 3 {
		t.Fatalf("backups = %v", rows)
	}
	ct, newest, damaged := rows[0], rows[1], rows[2]
	if ct["backup_type"] != "ct" || !acctest.BoolOf(ct["protected"]) || !acctest.BoolOf(ct["encrypted"]) || ct["verified"] != nil {
		t.Errorf("the protected, encrypted ct/200 = %v", ct)
	}
	if newest["backup_type"] != "vm" || newest["verified"] != "ok" || newest["verify_upid"] != verifyUPID || acctest.BoolOf(newest["encrypted"]) || len(acctest.Strs(t, newest["files"], "files")) != 2 {
		t.Errorf("the newest vm/100 = %v", newest)
	}
	if damaged["verified"] != "failed" || damaged["backup_time"] != "2026-12-11T14:40:00Z" {
		t.Errorf("the damaged vm/100 = %v", damaged)
	}
	if q := srv.Last(snapshotsCall).Query; q.Get("ns") != "lab" || q.Get("backup-type") != "vm" || q.Has("backup-id") {
		t.Errorf("the backups were asked for with %v", q)
	}

	if msg := s.CallErr(t, "backup_snapshot_list", map[string]any{"datastore": "backups", "backup_type": "tape"}); !strings.Contains(msg, "give vm, ct or host") {
		t.Errorf("a kind of backup there is not = %q", msg)
	}
}

// A backup the server gives no size for answers none, rather than a size of nothing.
func TestABackupWithNoSizeSaysNone(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer(snapshotsCall, `[{"backup-type":"vm","backup-id":"100","backup-time":1797720242,"protected":false,"size":4194304,"files":[]},{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"protected":false,"files":[]}]`)
	rows := acctest.Rows(t, session(t, srv, Options{}).Call(t, "backup_snapshot_list", map[string]any{"datastore": "backups"})["backups"], "backups")

	if len(rows) != 2 || acctest.Num(t, rows[0]["size_bytes"], "size_bytes") != 4194304 {
		t.Fatalf("backups = %v", rows)
	}
	if size, said := rows[1]["size_bytes"]; said {
		t.Errorf("a backup with no size says %v", size)
	}
}

// backup_snapshot_protect sends the backup by its name and the server's time, reads it back, and changes nothing on a dry run or when it is already
// as asked.
func TestBackupSnapshotProtectProtectsOneBackup(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer(snapshotsCall, vm100)
	srv.Answer(protectCall, "null")
	srv.Then(protectCall, func(pbstest.Request) {
		srv.Answer(snapshotsCall, strings.Replace(vm100, `"protected":false`, `"protected":true`, 1))
	})
	s := session(t, srv, everything)
	args := map[string]any{"datastore": "backups", "namespace": "lab", "backup_type": "vm", "backup_id": "100", "backup_time": "2026-12-19T22:44:02Z", "protected": true}

	dry := s.Call(t, "backup_snapshot_protect", with(args, "dry_run", true))
	if !acctest.BoolOf(dry["dry_run"]) || !strings.HasPrefix(strings.Join(acctest.Strs(t, dry["changes"], "changes"), ""), "would protect vm/100 taken 2026-12-19T22:44:02Z in backups, namespace lab") || len(srv.Requests(protectCall)) != 0 {
		t.Errorf("a dry run = %v", dry)
	}

	out := s.Call(t, "backup_snapshot_protect", args)
	if backup := acctest.Object(t, out["backup"], "backup"); !acctest.BoolOf(backup["protected"]) {
		t.Errorf("the backup read back = %v", backup)
	}
	sent := srv.Last(protectCall).Sent()
	for name, want := range map[string]any{"ns": "lab", "backup-type": "vm", "backup-id": "100", "backup-time": float64(1797720242), "protected": true} {
		if sent[name] != want {
			t.Errorf("%s was sent as %v, want %v", name, sent[name], want)
		}
	}

	if again := s.Call(t, "backup_snapshot_protect", args); len(acctest.Strs(t, again["changes"], "changes")) != 0 || !strings.Contains(acctest.Str(again["note"]), "already as asked") || len(srv.Requests(protectCall)) != 1 {
		t.Errorf("protecting a protected backup = %v", again)
	}

	if msg := s.CallErr(t, "backup_snapshot_protect", with(args, "backup_time", "2026-01-01T00:00:00Z")); !strings.Contains(msg, "there is no such backup") {
		t.Errorf("a backup there is not = %q", msg)
	}
	if msg := s.CallErr(t, "backup_snapshot_protect", map[string]any{"datastore": "backups", "backup_type": "vm", "backup_id": "", "backup_time": "", "protected": true}); !strings.Contains(msg, "backup_id is required") || !strings.Contains(msg, "backup_time is required") {
		t.Errorf("a backup not named = %q", msg)
	}
}

// backup_snapshot_delete says what would go and removes nothing without confirm, refuses a protected backup, and with confirm removes the one and
// looks that it is gone.
func TestBackupSnapshotDeleteRemovesOnlyWhenConfirmed(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer(snapshotsCall, vm100)
	srv.Answer(deleteCall, "null")
	srv.Then(deleteCall, func(pbstest.Request) {
		srv.Answer(snapshotsCall, `[{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"owner":"writer@pbs!backup","protected":false,"size":4194304,"files":[]}]`)
	})
	s := session(t, srv, everything)
	args := map[string]any{"datastore": "backups", "namespace": "lab", "backup_type": "vm", "backup_id": "100", "backup_time": "1797720242"}

	out := s.Call(t, "backup_snapshot_delete", args)
	if acctest.BoolOf(out["removed"]) || !strings.Contains(acctest.Str(out["note"]), "confirm removes it") || len(acctest.Strs(t, out["would_go"], "would_go")) != 1 || len(srv.Requests(deleteCall)) != 0 {
		t.Errorf("without confirm = %v", out)
	}

	out = s.Call(t, "backup_snapshot_delete", with(args, "confirm", true))
	if !acctest.BoolOf(out["removed"]) || out["would_go"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	if q := srv.Last(deleteCall).Query; q.Get("ns") != "lab" || q.Get("backup-type") != "vm" || q.Get("backup-id") != "100" || q.Get("backup-time") != "1797720242" {
		t.Errorf("the backup was removed with %v", q)
	}

	// the last of a group says so; a protected one is refused before anything is sent
	srv.Answer(snapshotsCall, strings.Replace(`[{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"protected":false,"size":4194304,"files":[]}]`, `"protected":false`, `"protected":true`, 1))
	if msg := s.CallErr(t, "backup_snapshot_delete", with(with(args, "backup_time", "2026-12-11T14:40:00Z"), "confirm", true)); !strings.Contains(msg, "is protected") || len(srv.Requests(deleteCall)) != 1 {
		t.Errorf("removing a protected backup = %q", msg)
	}
}

// with is arguments with one more, or one changed.
func with(args map[string]any, name string, value any) map[string]any {
	out := make(map[string]any, len(args)+1)
	maps.Copy(out, args)
	out[name] = value

	return out
}
