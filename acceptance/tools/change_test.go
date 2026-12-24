//go:build acceptance

package tools_test

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/tools"
)

// labBackup is the lab's one backup, by the arguments a tool names it with.
func labBackup(t *testing.T) map[string]any {
	t.Helper()

	backups := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Backups, "namespace": testenv.Lab})["backups"], "backups")
	if len(backups) != 1 {
		t.Fatalf("the lab has %d backups, want 1: %v", len(backups), backups)
	}

	return map[string]any{"datastore": testenv.Backups, "namespace": testenv.Lab, "backup_type": backups[0]["backup_type"], "backup_id": backups[0]["backup_id"], "backup_time": backups[0]["backup_time"]}
}

// with is arguments with one more.
func with(args map[string]any, name string, value any) map[string]any {
	out := map[string]any{name: value}
	maps.Copy(out, args)

	return out
}

// A backup is protected and unprotected, as the server reads it back; a dry run changes nothing.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestABackupIsProtectedAndLetGo(t *testing.T) {
	live(t)

	backup := labBackup(t)
	suite.PutBack(t, "backup_snapshot_protect", with(backup, "protected", false))

	dry := suite.Call(t, "backup_snapshot_protect", with(with(backup, "protected", true), "dry_run", true))
	if !acctest.BoolOf(dry["dry_run"]) || acctest.BoolOf(acctest.Object(t, dry["backup"], "backup")["protected"]) {
		t.Errorf("a dry run = %v", dry)
	}
	if acctest.BoolOf(labRow(t)["protected"]) {
		t.Fatal("a dry run protected the backup")
	}

	out := suite.Call(t, "backup_snapshot_protect", with(backup, "protected", true))
	if !acctest.BoolOf(acctest.Object(t, out["backup"], "backup")["protected"]) || !acctest.BoolOf(labRow(t)["protected"]) {
		t.Errorf("protecting = %v", out)
	}
	// a protected backup is not removed, confirmed or not
	if msg := suite.CallErr(t, "backup_snapshot_delete", with(backup, "confirm", true)); !strings.Contains(msg, "is protected") {
		t.Errorf("removing a protected backup = %q", msg)
	}

	out = suite.Call(t, "backup_snapshot_protect", with(backup, "protected", false))
	if acctest.BoolOf(acctest.Object(t, out["backup"], "backup")["protected"]) {
		t.Errorf("unprotecting = %v", out)
	}
}

// labRow is the lab's one backup as backup_snapshot_list gives it.
func labRow(t *testing.T) map[string]any {
	t.Helper()

	return acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Backups, "namespace": testenv.Lab})["backups"], "backups")[0]
}

// A backup taken for the test is removed only with confirm, and is gone after.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestABackupIsRemovedOnlyWhenConfirmed(t *testing.T) {
	live(t)

	host := fmt.Sprintf("tools-%d", time.Now().Unix())
	if err := world.Backup(t.Context(), testenv.Archive, "", host); err != nil {
		t.Fatal(err)
	}
	listed := func() []map[string]any {
		return acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Archive, "backup_type": "host", "backup_id": host})["backups"], "backups")
	}
	made := listed()
	if len(made) != 1 {
		t.Fatalf("the backup taken for the test = %v", made)
	}
	args := map[string]any{"datastore": testenv.Archive, "backup_type": "host", "backup_id": host, "backup_time": made[0]["backup_time"]}

	out := suite.Call(t, "backup_snapshot_delete", args)
	if acctest.BoolOf(out["removed"]) || len(acctest.Strs(t, out["would_go"], "would_go")) != 2 || len(listed()) != 1 {
		t.Errorf("without confirm = %v", out)
	}

	out = suite.Call(t, "backup_snapshot_delete", with(args, "confirm", true))
	if !acctest.BoolOf(out["removed"]) || out["note"] != nil || len(listed()) != 0 {
		t.Errorf("with confirm = %v, and the backups left are %v", out, listed())
	}
}

// Each job runs when asked, says what it would do on a dry run, and its task is followed to its end.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestJobsRunWhenAsked(t *testing.T) {
	live(t)

	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"verify_job_run", map[string]any{"id": testenv.VerifyLab}},
		{"prune_job_run", map[string]any{"id": testenv.PruneDaily}},
		{"sync_job_run", map[string]any{"id": testenv.CopyToArchive}},
		{"gc_run", map[string]any{"datastore": testenv.Archive}},
	} {
		t.Run(c.tool, func(t *testing.T) {
			dry := suite.Call(t, c.tool, with(c.args, "dry_run", true))
			if !acctest.BoolOf(dry["dry_run"]) || dry["task"] != nil || !strings.HasPrefix(strings.Join(acctest.Strs(t, dry["changes"], "changes"), ""), "would start") {
				t.Errorf("a dry run = %v", dry)
			}

			out := suite.Call(t, c.tool, c.args)
			upid := acctest.Str(acctest.Object(t, out["task"], "task")["upid"])
			if !strings.HasPrefix(upid, "UPID:") {
				t.Fatalf("%s = %v", c.tool, out)
			}
			if done := ended(t, upid); !strings.HasPrefix(acctest.Str(done["status"]), "OK") && !strings.HasPrefix(acctest.Str(done["status"]), "WARNINGS") {
				t.Errorf("the run of %s ended %v", c.tool, done)
			}
		})
	}
}

// A running task is stopped; one that ended first is left alone and says how it ended. The copy from the server that is not there fails either way,
// so stopping it changes nothing the other tests look at.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestARunningTaskIsStopped(t *testing.T) {
	live(t)

	upid := acctest.Str(acctest.Object(t, suite.Call(t, "sync_job_run", map[string]any{"id": testenv.CopyOffsite})["task"], "task")["upid"])
	dry := calm(t, "task_stop", map[string]any{"upid": upid, "dry_run": true})
	out := calm(t, "task_stop", map[string]any{"upid": upid})
	switch {
	case acctest.BoolOf(out["stopped"]):
		if acctest.BoolOf(dry["stopped"]) {
			t.Errorf("a dry run stopped it: %v", dry)
		}
	case acctest.Object(t, out["task"], "task")["status"] == "running":
		t.Errorf("a running task was not stopped = %v", out)
	}
	if done := ended(t, upid); acctest.BoolOf(done["ok"]) {
		t.Errorf("the copy from a server that is not there ended %v", done)
	}
}

// The token that may only look is refused every change by the server, in words that say what to give it.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestTheReaderIsRefusedEveryChange(t *testing.T) {
	reader := asReader(t, tools.Options{EnableWrite: true, EnableDelete: true})

	if msg := reader.CallErr(t, "verify_job_run", map[string]any{"id": testenv.VerifyLab}); !strings.Contains(msg, "may not do this") {
		t.Errorf("a reader running a verify = %q", msg)
	}
	if msg := reader.CallErr(t, "backup_snapshot_protect", with(labBackup(t), "protected", true)); !strings.Contains(msg, "may not do this") {
		t.Errorf("a reader protecting a backup = %q", msg)
	}
}
