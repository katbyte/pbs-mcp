//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// A backup client is given a datastore of its own, a namespace in it and a token that backs up there and nowhere else; the token's secret goes to a
// file only its owner reads, and what the client needs to sign in is answered beside it. Then the token is turned off, given a new secret, has its
// role taken away and is removed, and each time it is refused as it should be. Last the namespace and the datastore go, backups and all.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestABackupClientGetsAPlaceOfItsOwn(t *testing.T) {
	live(t)
	ctx := t.Context()

	const store, ns, user = "tools-store", "pve", "tools-pve@pbs"
	token := user + "!backup"
	suite.DeleteLaterIfThere(t, "user_delete", map[string]any{"user": user, "confirm": true}, "there is no")
	suite.DeleteLaterIfThere(t, "datastore_delete", map[string]any{"datastore": store, "destroy_data": true, "confirm": true}, "there is no")

	// the datastore
	dry := suite.Call(t, "datastore_create", map[string]any{"datastore": store, "path": "/datastore/" + store, "settings": map[string]any{"gc-schedule": later}, "dry_run": true})
	if !acctest.BoolOf(dry["dry_run"]) || dry["task"] != nil {
		t.Errorf("a dry run = %v", dry)
	}
	made := suite.Call(t, "datastore_create", map[string]any{"datastore": store, "path": "/datastore/" + store, "settings": map[string]any{"gc-schedule": later, "comment": "made by the tools"}, "wait": 600})
	if task := acctest.Object(t, made["task"], "task"); !acctest.BoolOf(task["ok"]) || acctest.Object(t, made["settings"], "settings")["path"] != "/datastore/"+store {
		t.Fatalf("making the datastore = %v", made)
	}
	if got := acctest.Object(t, suite.Call(t, "datastore_get", map[string]any{"datastore": store})["settings"], "settings"); got["gc-schedule"] != later {
		t.Errorf("datastore_get = %v", got)
	}

	// a datastore is changed and put back: kept read-only for upkeep a while, its comment gone
	parked := acctest.Object(t, suite.Call(t, "datastore_update", map[string]any{"datastore": store, "settings": map[string]any{"maintenance-mode": "type=read-only,message=moving disks"}})["settings"], "settings")
	if !strings.Contains(acctest.Str(parked["maintenance-mode"]), "read-only") {
		t.Errorf("parking the datastore = %v", parked)
	}
	back := acctest.Object(t, suite.Call(t, "datastore_update", map[string]any{"datastore": store, "unset": []any{"maintenance-mode", "comment"}})["settings"], "settings")
	if back["maintenance-mode"] != nil || back["comment"] != nil {
		t.Errorf("putting the datastore back = %v", back)
	}

	// what the client signs in with: the secret in a file
	file := filepath.Join(t.TempDir(), "pve.secret")
	out := suite.Call(t, "backup_token_create", map[string]any{"datastore": store, "namespace": ns, "user": user, "comment": "a made-up cluster", "secret_file": file})
	// the fingerprint in capitals, as the server's own pages give it
	upper := strings.ToUpper(world.Fingerprint)
	if out["token"] != token || out["secret"] != nil || out["secret_file"] != file || out["fingerprint"] != upper || out["namespace"] != ns || out["datastore"] != store {
		t.Fatalf("backup_token_create = %v", out)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the secret's file: %v, %v", info, err)
	}
	text, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		t.Fatal(err)
	}
	secret := suite.Secret(strings.TrimSpace(string(text)))
	if msg := suite.CallErr(t, "backup_token_create", map[string]any{"datastore": store, "namespace": ns, "user": user, "secret_file": file}); !strings.Contains(msg, "there already") {
		t.Errorf("writing over the secret's file = %q", msg)
	}

	// it backs up into its namespace, and nowhere else
	if err := world.BackupAs(ctx, token+":"+secret, store, ns, "tools-host"); err != nil {
		t.Fatalf("backing up with the new token: %v", err)
	}
	if err := world.BackupAs(ctx, token+":"+secret, store, "", "tools-host"); err == nil {
		t.Error("the token backed up outside its namespace")
	}
	if err := world.BackupAs(ctx, token+":"+secret, testenv.Archive, "", "tools-host"); err == nil {
		t.Error("the token backed up into another datastore")
	}

	// what it may do, as the acl and the server say
	tokens := acctest.Rows(t, suite.Call(t, "token_list", map[string]any{"user": user})["tokens"], "tokens")
	if len(tokens) != 1 || tokens[0]["token"] != token || !acctest.BoolOf(tokens[0]["enabled"]) {
		t.Errorf("token_list = %v", tokens)
	}
	grants := acctest.Rows(t, suite.Call(t, "acl_list", map[string]any{"who": token})["grants"], "grants")
	if len(grants) != 1 || grants[0]["path"] != "/datastore/"+store+"/"+ns || grants[0]["role"] != "DatastoreBackup" {
		t.Errorf("acl_list = %v", grants)
	}
	perms := acctest.Rows(t, suite.Call(t, "permission_list", map[string]any{"who": token, "path": "/datastore/" + store + "/" + ns})["permissions"], "permissions")
	if len(perms) != 1 || !slices.Contains(acctest.Strs(t, perms[0]["privileges"], "privileges"), "Datastore.Backup") {
		t.Errorf("permission_list = %v", perms)
	}
	roles := rows(t, suite, "role_list", nil, "roles", "role")
	if !slices.Contains(acctest.Strs(t, roles["DatastoreBackup"]["privileges"], "privileges"), "Datastore.Backup") {
		t.Errorf("role_list's DatastoreBackup = %v", roles["DatastoreBackup"])
	}

	// turned off, it is refused; back on, it is not
	suite.Call(t, "token_update", map[string]any{"user": user, "name": "backup", "enabled": false})
	if err := world.BackupAs(ctx, token+":"+secret, store, ns, "tools-host"); err == nil {
		t.Error("a disabled token backed up")
	}
	suite.Call(t, "token_update", map[string]any{"name": token, "enabled": true})

	// a new secret, answered once: the old one is refused
	renewed := suite.Call(t, "token_update", map[string]any{"name": token, "regenerate": true})
	fresh := suite.Secret(acctest.Str(renewed["secret"]))
	if err := world.BackupAs(ctx, token+":"+secret, store, ns, "tools-host"); err == nil {
		t.Error("the old secret still backs up")
	}
	if err := world.BackupAs(ctx, token+":"+fresh, store, ns, "tools-host"); err != nil {
		t.Errorf("the new secret: %v", err)
	}

	// its role taken away, it may not back up; given back, it may
	where := map[string]any{"path": "/datastore/" + store + "/" + ns, "role": "DatastoreBackup", "who": token}
	if dry := suite.Call(t, "acl_revoke", with(where, "dry_run", true)); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	suite.Call(t, "acl_revoke", where)
	if err := world.BackupAs(ctx, token+":"+fresh, store, ns, "tools-host"); err == nil {
		t.Error("a token with no role backed up")
	}
	if again := suite.Call(t, "acl_revoke", where); len(acctest.Strs(t, again["changes"], "changes")) != 0 {
		t.Errorf("taking away what is not there = %v", again)
	}
	suite.Call(t, "acl_grant", where)
	if err := world.BackupAs(ctx, token+":"+fresh, store, ns, "tools-host"); err != nil {
		t.Errorf("the role given back: %v", err)
	}

	// the token removed, it is refused
	if kept := suite.Call(t, "token_delete", map[string]any{"name": token}); acctest.BoolOf(kept["removed"]) || len(acctest.Strs(t, kept["would_go"], "would_go")) != 2 {
		t.Errorf("without confirm = %v", kept)
	}
	suite.Call(t, "token_delete", map[string]any{"name": token, "confirm": true})
	if err := world.BackupAs(ctx, token+":"+fresh, store, ns, "tools-host"); err == nil {
		t.Error("a removed token backed up")
	}

	// a namespace with backups goes only with them
	suite.Call(t, "namespace_create", map[string]any{"datastore": store, "namespace": ns + "/a"})
	if msg := suite.CallErr(t, "namespace_delete", map[string]any{"datastore": store, "namespace": ns, "confirm": true}); !strings.Contains(msg, "delete_backups") {
		t.Errorf("removing a namespace with backups = %q", msg)
	}
	gone := suite.Call(t, "namespace_delete", map[string]any{"datastore": store, "namespace": ns, "delete_backups": true, "confirm": true})
	if !acctest.BoolOf(gone["removed"]) || acctest.NumOr0(gone["removed_backups"]) < 1 {
		t.Errorf("removing it with its backups = %v", gone)
	}

	// the datastore, and every backup in it
	kept := suite.Call(t, "datastore_delete", map[string]any{"datastore": store, "destroy_data": true})
	if acctest.BoolOf(kept["removed"]) || !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), "|"), "every backup in /datastore/"+store) {
		t.Errorf("without confirm = %v", kept)
	}
	removed := suite.Call(t, "datastore_delete", map[string]any{"datastore": store, "destroy_data": true, "confirm": true, "wait": 600})
	if !acctest.BoolOf(removed["removed"]) || !acctest.BoolOf(acctest.Object(t, removed["task"], "task")["ok"]) {
		t.Errorf("with confirm = %v", removed)
	}
	if _, err := world.Exec(ctx, "test", "-e", "/datastore/"+store); err == nil {
		t.Error("its folder is still there")
	}
}

// A token made on its own answers its secret once, when no file is named; it may do nothing until it is granted a role.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestATokenIsMadeAndRemoved(t *testing.T) {
	live(t)

	const user, name = "audit@pbs", "tools-once"
	suite.DeleteLaterIfThere(t, "token_delete", map[string]any{"user": user, "name": name, "confirm": true}, "there is no")

	if dry := suite.Call(t, "token_create", map[string]any{"user": user, "name": name, "dry_run": true}); dry["secret"] != nil || !acctest.BoolOf(dry["dry_run"]) {
		t.Errorf("a dry run = %v", dry)
	}
	out := suite.Call(t, "token_create", map[string]any{"user": user, "name": name, "comment": "made by the tools", "expires": "2099-01-01T00:00:00Z"})
	secret := suite.Secret(acctest.Str(out["secret"]))
	if out["token"] != user+"!"+name || !strings.Contains(acctest.Str(out["note"]), "acl_grant") {
		t.Errorf("token_create = %v", out)
	}
	if err := world.BackupAs(t.Context(), user+"!"+name+":"+secret, testenv.Archive, "", "tools-host"); err == nil {
		t.Error("a token with no role backed up")
	}
	listed := rows(t, suite, "token_list", nil, "tokens", "token")[user+"!"+name]
	if listed["expires"] != "2099-01-01T00:00:00Z" || listed["comment"] != "made by the tools" {
		t.Errorf("token_list = %v", listed)
	}
	if gone := suite.Call(t, "token_delete", map[string]any{"user": user, "name": name, "confirm": true}); !acctest.BoolOf(gone["removed"]) {
		t.Errorf("token_delete = %v", gone)
	}
}
