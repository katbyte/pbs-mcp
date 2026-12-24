//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// A new tape on the virtual drive is labelled into a pool of its own, written to by hand and by a job, worked in its drive, read back into another
// datastore, marked and noted as away, then erased and forgotten, so the next run finds it new again.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestATapeIsWrittenAndReadBack(t *testing.T) {
	live(t)
	ctx := t.Context()

	const pool, job, ns, host = "tools-tapes", "tools-tape-job", "tools-tape", "tools-tape-host"
	drive := testenv.TapeDrive
	suite.DeleteLaterIfThere(t, "tape_pool_delete", map[string]any{"name": pool, "confirm": true}, "there is no")
	suite.DeleteLaterIfThere(t, "tape_backup_job_delete", map[string]any{"id": job, "confirm": true}, "there is no")
	for _, store := range []string{testenv.Backups, testenv.Archive} {
		suite.DeleteLaterIfThere(t, "namespace_delete", map[string]any{"datastore": store, "namespace": ns, "delete_backups": true, "confirm": true}, "has no namespace")
	}

	suite.Call(t, "tape_drive_list", nil)
	label := newTape(t)

	// labelled into a pool of its own
	suite.Call(t, "tape_pool_create", map[string]any{"name": pool, "settings": map[string]any{"comment": "made by the tools"}})
	suite.Call(t, "tape_drive_control", map[string]any{"drive": drive, "action": "load", "label": label, "wait": 300})
	if dry := suite.Call(t, "tape_label", map[string]any{"drive": drive, "label": label, "pool": pool, "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	suite.Call(t, "tape_label", map[string]any{"drive": drive, "label": label, "pool": pool, "wait": 300})
	if msg := suite.CallErr(t, "tape_label", map[string]any{"drive": drive, "label": label}); !strings.Contains(msg, "already") {
		t.Errorf("labelling it twice = %q", msg)
	}
	if tp := rows(t, suite, "tape_media_list", map[string]any{"pool": pool}, "tapes", "label")[label]; tp["status"] != "writable" {
		t.Errorf("the new tape = %v", tp)
	}

	// written to by hand, then by a job that finds nothing new
	suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Backups, "namespace": ns})
	if err := world.Backup(ctx, testenv.Backups, ns, host); err != nil {
		t.Fatal(err)
	}
	written := suite.Call(t, "tape_backup", map[string]any{"datastore": testenv.Backups, "namespace": ns, "pool": pool, "drive": drive, "wait": 600})
	if task := acctest.Object(t, written["task"], "task"); !acctest.BoolOf(task["ok"]) {
		t.Fatalf("tape_backup = %v", written)
	}
	content := acctest.Rows(t, suite.Call(t, "tape_media_content", map[string]any{"pool": pool})["backups"], "backups")
	if len(content) != 1 || content[0]["label"] != label || !strings.HasPrefix(acctest.Str(content[0]["backup"]), "ns/"+ns+"/host/"+host+"/") {
		t.Fatalf("what is on tape = %v", content)
	}
	set := acctest.Str(content[0]["media_set_uuid"])
	suite.Call(t, "tape_backup_job_create", map[string]any{"id": job, "settings": map[string]any{"store": testenv.Backups, "ns": ns, "pool": pool, "drive": drive, "comment": "made by the tools"}})
	if ran := suite.Call(t, "tape_backup_job_run", map[string]any{"id": job, "wait": 600}); !acctest.BoolOf(acctest.Object(t, ran["task"], "task")["ok"]) {
		t.Errorf("tape_backup_job_run = %v", ran)
	}
	if msg := suite.CallErr(t, "tape_backup", map[string]any{"datastore": testenv.Backups, "pool": pool, "drive": "no-drive"}); !strings.Contains(msg, "no-drive") {
		t.Errorf("a drive there is not = %q", msg)
	}

	// worked in its drive
	for _, action := range []string{"rewind", "catalog", "inventory", "unload"} {
		if out := suite.Call(t, "tape_drive_control", map[string]any{"drive": drive, "action": action, "wait": 300}); !acctest.BoolOf(acctest.Object(t, out["task"], "task")["ok"]) {
			t.Errorf("%s = %v", action, out)
		}
	}
	if msg := suite.CallErr(t, "tape_drive_control", map[string]any{"drive": "no-drive", "action": "rewind", "wait": 300}); !strings.Contains(msg, "no-drive") {
		t.Errorf("a drive there is not = %q", msg)
	}

	// read back into another datastore
	if msg := suite.CallErr(t, "tape_restore", map[string]any{"media_set": "no-such-set", "drive": drive, "datastore": testenv.Archive}); !strings.Contains(msg, "no media set") {
		t.Errorf("a media set there is not = %q", msg)
	}
	restored := suite.Call(t, "tape_restore", map[string]any{"media_set": set, "drive": drive, "datastore": testenv.Archive, "wait": 600})
	if !acctest.BoolOf(acctest.Object(t, restored["task"], "task")["ok"]) {
		t.Fatalf("tape_restore = %v", restored)
	}
	if back := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Archive, "namespace": ns})["backups"], "backups"); len(back) != 1 || back[0]["backup_id"] != host {
		t.Errorf("what came back = %v", back)
	}

	// marked, and noted as away
	suite.Call(t, "tape_media_update", map[string]any{"label": label, "status": "full"})
	if tp := rows(t, suite, "tape_media_list", map[string]any{"pool": pool}, "tapes", "label")[label]; tp["status"] != "full" {
		t.Errorf("marked full = %v", tp)
	}
	if same := suite.Call(t, "tape_media_update", map[string]any{"label": label, "status": "full"}); len(acctest.Strs(t, same["changes"], "changes")) != 0 {
		t.Errorf("marking it full again = %v", same)
	}
	suite.Call(t, "tape_media_update", map[string]any{"label": label, "status": ""})
	if msg := suite.CallErr(t, "tape_media_update", map[string]any{"label": label, "status": "lost"}); !strings.Contains(msg, "full, damaged, retired") {
		t.Errorf("a status there is not = %q", msg)
	}
	// a tape noted as in a vault is listed there, but one the virtual drive can see is listed online again at once, as it is
	if out := suite.Call(t, "tape_media_update", map[string]any{"label": label, "vault": "tools-vault"}); len(acctest.Strs(t, out["changes"], "changes")) != 1 {
		t.Errorf("noting it away = %v", out)
	}
	if where := acctest.Str(rows(t, suite, "tape_media_list", map[string]any{"pool": pool}, "tapes", "label")[label]["location"]); where == "vault-tools-vault" {
		suite.Call(t, "tape_media_update", map[string]any{"label": label, "vault": ""})
	} else if !strings.HasPrefix(where, "online-") {
		t.Errorf("noted as away, it is listed %q", where)
	}

	// erased and forgotten
	suite.Call(t, "tape_drive_control", map[string]any{"drive": drive, "action": "load", "label": label, "wait": 300})
	if msg := suite.CallErr(t, "tape_format", map[string]any{"drive": drive, "label": "vt9999", "confirm": true}); !strings.Contains(msg, "not vt9999") {
		t.Errorf("erasing another tape than the one in the drive = %q", msg)
	}
	if kept := suite.Call(t, "tape_format", map[string]any{"drive": drive, "label": label}); acctest.BoolOf(kept["removed"]) || !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), "media set") {
		t.Errorf("without confirm = %v", kept)
	}
	if msg := suite.CallErr(t, "tape_media_delete", map[string]any{"label": label, "confirm": true}); !strings.Contains(msg, "force") {
		t.Errorf("forgetting a tape in a media set without force = %q", msg)
	}
	// forgotten first: an erased tape has no label to be known by
	if forgot := suite.Call(t, "tape_media_delete", map[string]any{"label": label, "force": true, "confirm": true}); !acctest.BoolOf(forgot["removed"]) {
		t.Errorf("forgetting it = %v", forgot)
	}
	if _, ok := rows(t, suite, "tape_media_list", nil, "tapes", "label")[label]; ok {
		t.Errorf("%s is listed once forgotten", label)
	}
	suite.Call(t, "tape_format", map[string]any{"drive": drive, "label": label, "confirm": true, "wait": 300})
	suite.Call(t, "tape_drive_control", map[string]any{"drive": drive, "action": "unload", "wait": 300})
}

// newTape is a tape in the virtual drive's changer the server does not know yet. Once the test is done it is erased, then forgotten, so a run that
// fails part way leaves it new for the next.
func newTape(t *testing.T) string {
	t.Helper()

	drive := testenv.TapeDrive
	var label string
	for _, tp := range acctest.Rows(t, suite.Call(t, "tape_media_list", map[string]any{"drive": drive})["in_drive"], "in_drive") {
		if !acctest.BoolOf(tp["known"]) && label == "" {
			label = acctest.Str(tp["label"])
		}
	}
	if label == "" {
		t.Fatal("the virtual drive has no new tape to label")
	}

	suite.DeleteLaterIfThere(t, "tape_media_delete", map[string]any{"label": label, "force": true, "confirm": true}, "no tape labelled")
	t.Cleanup(func() {
		if _, err := suite.Invoke("tape_drive_control", map[string]any{"drive": drive, "action": "load", "label": label, "wait": 300}); err == nil {
			_, _ = suite.Invoke("tape_format", map[string]any{"drive": drive, "confirm": true, "wait": 300})
			_, _ = suite.Invoke("tape_drive_control", map[string]any{"drive": drive, "action": "unload", "wait": 300})
		}
	})

	return label
}

// A tape key is made behind a password, given a new one, kept while a pool uses it, and removed; a tape with no key gives none back.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestATapeKeyIsKeptBehindItsPassword(t *testing.T) {
	live(t)

	dir := t.TempDir()
	old, next := filepath.Join(dir, "old"), filepath.Join(dir, "new")
	for file, pw := range map[string]string{old: "made-up-tape-password-1", next: "made-up-tape-password-2"} {
		if err := os.WriteFile(file, []byte(suite.Secret(pw)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const pool = "tools-sealed"
	suite.DeleteLaterIfThere(t, "tape_pool_delete", map[string]any{"name": pool, "confirm": true}, "there is no")

	if msg := suite.CallErr(t, "tape_key_create", map[string]any{"password_file": old, "hint": "made-up-tape-password-1"}); !strings.Contains(msg, "hint has the password") {
		t.Errorf("a hint with the password in it = %q", msg)
	}
	made := suite.Call(t, "tape_key_create", map[string]any{"password_file": old, "hint": "the first made-up one"})
	fp := acctest.Str(made["fingerprint"])
	if fp == "" {
		t.Fatalf("tape_key_create = %v", made)
	}
	suite.DeleteLaterIfThere(t, "tape_key_delete", map[string]any{"fingerprint": fp, "confirm": true}, "no tape key")

	// in use by a pool, it stays
	suite.Call(t, "tape_pool_create", map[string]any{"name": pool, "settings": map[string]any{"encrypt": fp}})
	if k := rows(t, suite, "tape_key_list", nil, "keys", "fingerprint")[fp]; len(acctest.Strs(t, k["pools"], "pools")) != 1 {
		t.Errorf("the key in use = %v", k)
	}
	if msg := suite.CallErr(t, "tape_key_delete", map[string]any{"fingerprint": fp, "confirm": true}); !strings.Contains(msg, pool) {
		t.Errorf("removing a key a pool uses = %q", msg)
	}
	suite.Call(t, "tape_pool_delete", map[string]any{"name": pool, "confirm": true})

	// a new password: the old one no longer opens it
	suite.Call(t, "tape_key_update", map[string]any{"fingerprint": fp, "password_file": old, "new_password_file": next, "hint": "the second made-up one"})
	if k := rows(t, suite, "tape_key_list", nil, "keys", "fingerprint")[fp]; k["hint"] != "the second made-up one" {
		t.Errorf("the key's new hint = %v", k)
	}
	if msg := suite.CallErr(t, "tape_key_update", map[string]any{"fingerprint": fp, "password_file": old, "new_password_file": next, "hint": "again"}); msg == "" {
		t.Error("the old password still opened the key")
	}

	// a tape written without a key has none to give back, and an empty drive has no tape to read
	if msg := suite.CallErr(t, "tape_key_restore", map[string]any{"drive": testenv.TapeDrive, "password_file": next}); !strings.Contains(msg, "no tape could be read") {
		t.Errorf("restoring from an empty drive = %q", msg)
	}
	label := newTape(t)
	suite.Call(t, "tape_drive_control", map[string]any{"drive": testenv.TapeDrive, "action": "load", "label": label, "wait": 300})
	suite.Call(t, "tape_label", map[string]any{"drive": testenv.TapeDrive, "label": label, "wait": 300})
	if msg := suite.CallErr(t, "tape_key_restore", map[string]any{"drive": testenv.TapeDrive, "password_file": next}); !strings.Contains(msg, label+", was written without a key") {
		t.Errorf("restoring from a tape with no key = %q", msg)
	}

	if kept := suite.Call(t, "tape_key_delete", map[string]any{"fingerprint": fp}); acctest.BoolOf(kept["removed"]) {
		t.Errorf("without confirm = %v", kept)
	}
	suite.Call(t, "tape_key_delete", map[string]any{"fingerprint": fp, "confirm": true})
}
