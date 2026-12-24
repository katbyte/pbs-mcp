//go:build acceptance

package tools_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// A group of backups of its own is kept in order through the tools: notes written and read, its files and what its archive holds listed, verified,
// pruned to one, given to another owner, moved to another namespace, its namespace renamed, copied to another datastore, and removed.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestABackupGroupIsKeptInOrder(t *testing.T) {
	live(t)
	ctx := t.Context()

	const ns, host = "tools-upkeep", "tools-host"
	suite.DeleteLaterIfThere(t, "namespace_delete", map[string]any{"datastore": testenv.Backups, "namespace": ns, "delete_backups": true, "confirm": true}, "has no namespace")
	suite.DeleteLaterIfThere(t, "namespace_delete", map[string]any{"datastore": testenv.Archive, "namespace": "tools-copy", "delete_backups": true, "confirm": true}, "has no namespace")
	suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Backups, "namespace": ns})
	for i := range 3 {
		// a backup is known by the second it was taken, so two in the same second are one too many
		if i > 0 {
			time.Sleep(time.Second)
		}
		if err := world.Backup(ctx, testenv.Backups, ns, host); err != nil {
			t.Fatal(err)
		}
	}
	g := map[string]any{"datastore": testenv.Backups, "namespace": ns, "backup_type": "host", "backup_id": host}
	backups := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", g)["backups"], "backups")
	if len(backups) != 3 {
		t.Fatalf("backup_snapshot_list = %v", backups)
	}
	newest := with(g, "backup_time", backups[0]["backup_time"])

	// notes, of the group and of one backup
	suite.Call(t, "backup_notes_set", with(g, "notes", "a made-up host\nkept for the tools' tests"))
	if got := acctest.Strs(t, suite.Call(t, "backup_notes_get", g)["lines"], "lines"); strings.Join(got, "|") != "a made-up host|kept for the tools' tests" {
		t.Errorf("the group's notes = %v", got)
	}
	if same := suite.Call(t, "backup_notes_set", with(g, "notes", "a made-up host\nkept for the tools' tests")); len(acctest.Strs(t, same["changes"], "changes")) != 0 {
		t.Errorf("writing the same notes = %v", same)
	}
	suite.Call(t, "backup_notes_set", with(newest, "notes", "the newest"))
	if got := acctest.Strs(t, suite.Call(t, "backup_notes_get", newest)["lines"], "lines"); strings.Join(got, "|") != "the newest" {
		t.Errorf("the backup's notes = %v", got)
	}

	// what it holds
	files := rows(t, suite, "backup_snapshot_files", newest, "files", "name")
	if _, ok := files["root.pxar.didx"]; !ok || files["root.pxar.didx"]["crypt_mode"] != "none" {
		t.Errorf("its files = %v", files)
	}
	archives := rows(t, suite, "backup_snapshot_files", with(newest, "path", "/"), "entries", "name")
	if archives["root.pxar.didx"]["kind"] != "directory" {
		t.Fatalf("its archives = %v", archives)
	}
	inside := rows(t, suite, "backup_snapshot_files", with(newest, "path", archives["root.pxar.didx"]["path"]), "entries", "name")
	if inside["data"]["kind"] != "file" || !acctest.BoolOf(inside["data"]["leaf"]) {
		t.Errorf("inside root.pxar.didx = %v", inside)
	}
	if msg := suite.CallErr(t, "backup_snapshot_files", with(newest, "path", "/nothere.pxar.didx")); !strings.Contains(msg, "not found") {
		t.Errorf("a place there is not = %q", msg)
	}

	// verified
	verified := suite.Call(t, "backup_verify", with(g, "wait", 600))
	if task := acctest.Object(t, verified["task"], "task"); !acctest.BoolOf(task["ok"]) {
		t.Fatalf("backup_verify = %v", verified)
	}
	for _, b := range acctest.Rows(t, suite.Call(t, "backup_snapshot_list", g)["backups"], "backups") {
		if b["verified"] != "ok" {
			t.Errorf("after the verify, %v reads %v", b["backup_time"], b["verified"])
		}
	}

	// pruned to the newest: first what would go, then gone
	whole := suite.Call(t, "backup_prune", map[string]any{"datastore": testenv.Backups, "namespace": ns, "keep_last": 5, "wait": 600})
	if acctest.BoolOf(whole["removed"]) || !acctest.BoolOf(acctest.Object(t, whole["task"], "task")["ok"]) {
		t.Errorf("a namespace's prune without confirm = %v", whole)
	}
	dry := suite.Call(t, "backup_prune", with(g, "keep_last", 1))
	if len(acctest.Strs(t, dry["would_go"], "would_go")) != 2 || len(acctest.Rows(t, dry["backups"], "backups")) != 3 || acctest.BoolOf(dry["removed"]) {
		t.Errorf("without confirm = %v", dry)
	}
	if left := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", g)["backups"], "backups"); len(left) != 3 {
		t.Fatalf("a prune without confirm removed backups: %d left", len(left))
	}
	suite.Call(t, "backup_prune", with(with(g, "keep_last", 1), "confirm", true))
	left := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", g)["backups"], "backups")
	if len(left) != 1 || left[0]["backup_time"] != newest["backup_time"] {
		t.Errorf("after the prune = %v", left)
	}

	// another owner, then another namespace
	suite.Call(t, "backup_group_update", with(g, "owner", testenv.Writer))
	owned := suite.Call(t, "backup_group_update", with(g, "owner", testenv.Writer))
	if len(acctest.Strs(t, owned["changes"], "changes")) != 0 || acctest.Object(t, owned["group"], "group")["owner"] != testenv.Writer {
		t.Errorf("its owner = %v", owned)
	}
	suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Backups, "namespace": ns + "/moved"})
	moved := suite.Call(t, "backup_group_update", with(with(g, "move_to", ns+"/moved"), "wait", 600))
	if got := acctest.Object(t, moved["group"], "group"); got["namespace"] != ns+"/moved" || got["owner"] != testenv.Writer {
		t.Errorf("moved = %v", moved)
	}
	suite.Call(t, "namespace_move", map[string]any{"datastore": testenv.Backups, "namespace": ns + "/moved", "to": ns + "/renamed", "wait": 600})
	names := rows(t, suite, "namespace_list", map[string]any{"datastore": testenv.Backups}, "namespaces", "namespace")
	if _, ok := names[ns+"/renamed"]; !ok {
		t.Errorf("after the move the namespaces are %v", slices.Sorted(maps.Keys(names)))
	}
	if _, ok := names[ns+"/moved"]; ok {
		t.Error("the namespace it moved from is still there")
	}
	renamed := map[string]any{"datastore": testenv.Backups, "namespace": ns + "/renamed", "backup_type": "host", "backup_id": host}

	// copied to another datastore here, then pushed to a remote that is not there
	suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Archive, "namespace": "tools-copy"})
	copied := suite.Call(t, "datastore_sync", map[string]any{"direction": "pull", "datastore": testenv.Archive, "namespace": "tools-copy", "remote_datastore": testenv.Backups, "remote_namespace": ns + "/renamed", "wait": 600})
	if !acctest.BoolOf(acctest.Object(t, copied["task"], "task")["ok"]) {
		t.Fatalf("datastore_sync = %v", copied)
	}
	if got := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Archive, "namespace": "tools-copy", "backup_type": "host", "backup_id": host})["backups"], "backups"); len(got) != 1 {
		t.Errorf("the copy holds %v", got)
	}
	if msg := suite.CallErr(t, "datastore_sync", map[string]any{"direction": "push", "datastore": testenv.Backups, "namespace": ns + "/renamed", "remote": testenv.Offsite, "remote_datastore": testenv.Backups, "wait": 600}); !strings.Contains(msg, "failed") && !strings.Contains(msg, "Connect") {
		t.Errorf("a push to a remote that is not there = %q", msg)
	}

	// removed
	kept := suite.Call(t, "backup_group_delete", renamed)
	if acctest.BoolOf(kept["removed"]) || !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), "1 backups") {
		t.Errorf("without confirm = %v", kept)
	}
	if gone := suite.Call(t, "backup_group_delete", with(renamed, "confirm", true)); !acctest.BoolOf(gone["removed"]) || acctest.NumOr0(gone["removed_backups"]) != 1 {
		t.Errorf("with confirm = %v", gone)
	}
	if msg := suite.CallErr(t, "backup_group_delete", renamed); !strings.Contains(msg, "there is no group") {
		t.Errorf("once removed = %q", msg)
	}
}
