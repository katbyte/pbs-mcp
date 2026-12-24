//go:build acceptance

package tools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// A key the server makes encrypts a copy pushed to another server, here the server itself as a remote, and decrypts it pulled back; then it is
// archived and removed.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestACopyIsEncryptedAndReadBack(t *testing.T) {
	live(t)
	ctx := t.Context()

	const key, self, ns, host = "tools-key", "tools-self", "tools-encrypted", "tools-secret-host"
	id, secret, _ := strings.Cut(world.AdminToken, ":")
	// a key is removed only once archived
	suite.DeleteLaterIfThere(t, "encryption_key_delete", map[string]any{"id": key, "confirm": true}, "no encryption key")
	t.Cleanup(func() { _, _ = suite.Invoke("encryption_key_archive", map[string]any{"id": key}) })
	suite.DeleteLaterIfThere(t, "remote_delete", map[string]any{"name": self, "confirm": true}, "no remote")
	for _, store := range []string{testenv.Archive, testenv.Backups} {
		suite.DeleteLaterIfThere(t, "namespace_delete", map[string]any{"datastore": store, "namespace": ns, "delete_backups": true, "confirm": true}, "has no namespace")
	}

	// a key, with its copy kept here
	copyFile := filepath.Join(t.TempDir(), "key.json")
	made := suite.Call(t, "encryption_key_create", map[string]any{"id": key, "secret_file": copyFile})
	kept, err := os.ReadFile(filepath.Clean(copyFile))
	var keyFile struct{ Data string }
	if err != nil || json.Unmarshal(kept, &keyFile) != nil || keyFile.Data == "" || made["fingerprint"] == nil {
		t.Fatalf("encryption_key_create = %v, the copy %d bytes, %v", made, len(kept), err)
	}
	suite.Secret(keyFile.Data)
	if msg := suite.CallErr(t, "encryption_key_create", map[string]any{"id": key}); !strings.Contains(msg, "already") {
		t.Errorf("making it twice = %q", msg)
	}
	if msg := suite.CallErr(t, "encryption_key_delete", map[string]any{"id": key, "confirm": true}); !strings.Contains(msg, "archive it first") {
		t.Errorf("removing it in use = %q", msg)
	}

	// a backup of its own, and the server as its own remote
	for _, n := range []string{ns, ns + "/plain"} {
		suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Backups, "namespace": n})
	}
	for _, n := range []string{ns, ns + "/sealed"} {
		suite.Call(t, "namespace_create", map[string]any{"datastore": testenv.Archive, "namespace": n})
	}
	if err := world.Backup(ctx, testenv.Backups, ns, host); err != nil {
		t.Fatal(err)
	}
	suite.Call(t, "remote_create", map[string]any{"name": self, "settings": map[string]any{"host": "127.0.0.1", "auth-id": id, "password": suite.Secret(secret), "fingerprint": world.Fingerprint}})

	// pushed with the key: the copy is encrypted
	suite.Call(t, "datastore_sync", map[string]any{"direction": "push", "datastore": testenv.Backups, "namespace": ns, "remote": self, "remote_datastore": testenv.Archive, "remote_namespace": ns + "/sealed", "keys": []string{key}, "wait": 600})
	sealed := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Archive, "namespace": ns + "/sealed"})["backups"], "backups")
	if len(sealed) != 1 || !acctest.BoolOf(sealed[0]["encrypted"]) {
		t.Fatalf("the pushed copy = %v", sealed)
	}

	// pulled back with it: decrypted
	if msg := suite.CallErr(t, "datastore_sync", map[string]any{"direction": "pull", "datastore": testenv.Archive, "remote_datastore": testenv.Archive, "remote_namespace": ns + "/sealed"}); !strings.Contains(msg, "not copied into itself") {
		t.Errorf("a pull within one datastore = %q", msg)
	}
	suite.Call(t, "datastore_sync", map[string]any{"direction": "pull", "datastore": testenv.Backups, "namespace": ns + "/plain", "remote_datastore": testenv.Archive, "remote_namespace": ns + "/sealed", "keys": []string{key}, "wait": 600})
	plain := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Backups, "namespace": ns + "/plain"})["backups"], "backups")
	if len(plain) != 1 || acctest.BoolOf(plain[0]["encrypted"]) {
		t.Errorf("the copy pulled back = %v", plain)
	}

	// archived, brought back, archived, removed
	if dry := suite.Call(t, "encryption_key_archive", map[string]any{"id": key, "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	suite.Call(t, "encryption_key_archive", map[string]any{"id": key})
	if in := rows(t, suite, "encryption_key_list", nil, "keys", "id"); in[key] != nil {
		t.Errorf("an archived key is listed: %v", in[key])
	}
	if all := rows(t, suite, "encryption_key_list", map[string]any{"archived": true}, "keys", "id"); !acctest.BoolOf(all[key]["archived"]) {
		t.Errorf("the archived key = %v", all[key])
	}
	suite.Call(t, "encryption_key_archive", map[string]any{"id": key, "undo": true})
	if all := rows(t, suite, "encryption_key_list", nil, "keys", "id"); all[key] == nil || acctest.BoolOf(all[key]["archived"]) {
		t.Errorf("the key brought back = %v", all[key])
	}
	suite.Call(t, "encryption_key_archive", map[string]any{"id": key})
	if kept := suite.Call(t, "encryption_key_delete", map[string]any{"id": key}); acctest.BoolOf(kept["removed"]) {
		t.Errorf("without confirm = %v", kept)
	}
	suite.Call(t, "encryption_key_delete", map[string]any{"id": key, "confirm": true})
	if msg := suite.CallErr(t, "encryption_key_delete", map[string]any{"id": key, "confirm": true}); !strings.Contains(msg, "no encryption key") {
		t.Errorf("once removed = %q", msg)
	}
}

// Word of the server reaches where it is sent: a test notification to a webhook here arrives, and one to a mail target with no address fails
// saying so. Who has a second factor is listed, and unlocking one not locked out changes nothing.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestANotificationArrives(t *testing.T) {
	live(t)

	hook, err := testenv.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const target = "tools-hook"
	suite.DeleteLaterIfThere(t, "notification_target_delete", map[string]any{"name": target, "confirm": true}, "no notification target")
	suite.Call(t, "notification_target_create", map[string]any{"name": target, "type": "webhook", "settings": map[string]any{"url": hook.URL + "pbs", "method": "post"}})
	sent := suite.Call(t, "notification_target_test", map[string]any{"name": target})
	select {
	case got := <-hook.Got:
		if !strings.HasPrefix(got, "POST /pbs") {
			t.Errorf("the webhook was sent %q", got)
		}
	case <-time.After(time.Minute):
		t.Errorf("notification_target_test = %v, and nothing arrived", sent)
	}
	if msg := suite.CallErr(t, "notification_target_test", map[string]any{"name": "mail-to-root"}); !strings.Contains(msg, "no recipients") {
		t.Errorf("a mail target with no address = %q", msg)
	}
	if msg := suite.CallErr(t, "notification_target_test", map[string]any{"name": "nothere"}); !strings.Contains(msg, "nothere") {
		t.Errorf("a target there is not = %q", msg)
	}

	users := rows(t, suite, "tfa_list", nil, "users", "user")
	if f := acctest.Rows(t, users["audit@pbs"]["factors"], "factors"); len(f) != 1 || f[0]["type"] != "recovery" {
		t.Errorf("audit@pbs's second factors = %v", users["audit@pbs"])
	}
	if out := suite.Call(t, "user_unlock", map[string]any{"user": "audit@pbs"}); !strings.Contains(acctest.Str(out["note"]), "not locked") {
		t.Errorf("unlocking one not locked = %v", out)
	}
	if msg := suite.CallErr(t, "user_unlock", map[string]any{"user": "admin@pbs"}); !strings.Contains(msg, "no second factor") {
		t.Errorf("one with no second factor = %q", msg)
	}
}
