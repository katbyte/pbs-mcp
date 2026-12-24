package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// withTokens is the stand-in with one user and its token, which the server lists without enable because it is on.
func withTokens(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /access/users", `[{"userid":"audit@pbs"}]`)
	srv.Answer("GET /access/users/audit@pbs/token", `[{"tokenid":"audit@pbs!reader","token-name":"reader","comment":"looks only"}]`)
	srv.Answer("GET /access/acl", `[{"path":"/","roleid":"Audit","ugid":"audit@pbs!reader","ugid_type":"user","propagate":true},{"path":"/","roleid":"Audit","ugid":"audit@pbs","ugid_type":"user","propagate":true}]`)
	srv.Answer("POST /access/users/audit@pbs/token/once", `{"tokenid":"audit@pbs!once","value":"made-up-token-secret"}`)
	srv.Answer("PUT /access/users/audit@pbs/token/reader", `{"secret":"made-up-new-secret"}`)
	srv.Answer("DELETE /access/users/audit@pbs/token/reader", "null")
	srv.Answer("PUT /access/acl", "null")

	return srv
}

// A new token's secret goes to a file only its owner reads, or into the answer once; a file it cannot go to is refused before the token is made.
func TestATokensSecretGoesWhereItIsAsked(t *testing.T) {
	t.Parallel()

	srv := withTokens(t)
	s := session(t, srv, everything)
	dir := t.TempDir()

	file := filepath.Join(dir, "once.secret")
	out := s.Call(t, "token_create", map[string]any{"user": "audit@pbs", "name": "once", "secret_file": file})
	if out["secret"] != nil || out["secret_file"] != file || out["token"] != "audit@pbs!once" {
		t.Errorf("with a file = %v", out)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v, %v", info, err)
	}
	if text, _ := os.ReadFile(filepath.Clean(file)); strings.TrimSpace(string(text)) != "made-up-token-secret" {
		t.Errorf("the file holds %q", text)
	}

	for file, says := range map[string]string{file: "is there already", "relative.secret": "absolute", filepath.Join(dir, "nowhere", "x"): "no folder"} {
		if msg := s.CallErr(t, "token_create", map[string]any{"user": "audit@pbs", "name": "once", "secret_file": file}); !strings.Contains(msg, says) {
			t.Errorf("secret_file %s = %q, want it to say %q", file, msg, says)
		}
	}
	if n := len(srv.Requests("POST /access/users/audit@pbs/token/once")); n != 1 {
		t.Errorf("a refused file still made a token: %d made", n)
	}

	if out := s.Call(t, "token_create", map[string]any{"name": "audit@pbs!once"}); out["secret"] != "made-up-token-secret" || out["secret_file"] != nil {
		t.Errorf("without a file = %v", out)
	}
	if msg := s.CallErr(t, "token_create", map[string]any{"user": "audit@pbs", "name": "reader"}); !strings.Contains(msg, "regenerate") {
		t.Errorf("one there already = %q", msg)
	}
	if msg := s.CallErr(t, "token_create", map[string]any{"user": "audit", "name": "x"}); !strings.Contains(msg, "user@realm") {
		t.Errorf("a user with no realm = %q", msg)
	}
}

// A token the server lists without enable is on; turning it off sends that it is off, and a new secret is answered once.
func TestATokenIsChangedAndRemoved(t *testing.T) {
	t.Parallel()

	srv := withTokens(t)
	s := session(t, srv, everything)

	tokens := acctest.Rows(t, s.Call(t, "token_list", nil)["tokens"], "tokens")
	if len(tokens) != 1 || !acctest.BoolOf(tokens[0]["enabled"]) || tokens[0]["user"] != "audit@pbs" || tokens[0]["name"] != "reader" {
		t.Errorf("token_list = %v", tokens)
	}

	if same := s.Call(t, "token_update", map[string]any{"name": "audit@pbs!reader", "enabled": true}); len(acctest.Strs(t, same["changes"], "changes")) != 0 {
		t.Errorf("enabling one that is on = %v", same)
	}
	off := s.Call(t, "token_update", map[string]any{"name": "audit@pbs!reader", "enabled": false})
	if strings.Join(acctest.Strs(t, off["changes"], "changes"), "") != "disabled it" || !acctest.IsBool(sentBody(t, srv, "PUT /access/users/audit@pbs/token/reader")["enable"], false) {
		t.Errorf("disabling it = %v, sent %s", off, srv.Last("PUT /access/users/audit@pbs/token/reader").Body)
	}

	renewed := s.Call(t, "token_update", map[string]any{"user": "audit@pbs", "name": "reader", "regenerate": true})
	if renewed["secret"] != "made-up-new-secret" || !acctest.BoolOf(sentBody(t, srv, "PUT /access/users/audit@pbs/token/reader")["regenerate"]) {
		t.Errorf("a new secret = %v", renewed)
	}
	if msg := s.CallErr(t, "token_update", map[string]any{"name": "audit@pbs!reader", "secret_file": "/x"}); !strings.Contains(msg, "regenerate") {
		t.Errorf("a file with no new secret = %q", msg)
	}

	kept := s.Call(t, "token_delete", map[string]any{"name": "audit@pbs!reader"})
	if goes := acctest.Strs(t, kept["would_go"], "would_go"); len(goes) != 2 || goes[1] != "its role Audit on /" || acctest.BoolOf(kept["removed"]) {
		t.Errorf("without confirm = %v", kept)
	}
	if gone := s.Call(t, "token_delete", map[string]any{"name": "audit@pbs!reader", "confirm": true}); !acctest.BoolOf(gone["removed"]) || len(srv.Requests("DELETE /access/users/audit@pbs/token/reader")) != 1 {
		t.Errorf("with confirm = %v", gone)
	}
	if msg := s.CallErr(t, "token_delete", map[string]any{"name": "audit@pbs!gone", "confirm": true}); !strings.Contains(msg, "audit@pbs!reader") {
		t.Errorf("one there is not = %q", msg)
	}
}

// A role is granted only when it is not there already, and taken away only when it is.
func TestARoleIsGrantedAndTakenAwayOnce(t *testing.T) {
	t.Parallel()

	srv := withTokens(t)
	s := session(t, srv, everything)

	if same := s.Call(t, "acl_grant", map[string]any{"path": "/", "role": "Audit", "who": "audit@pbs"}); len(acctest.Strs(t, same["changes"], "changes")) != 0 || len(srv.Requests("PUT /access/acl")) != 0 {
		t.Errorf("granting what is there = %v", same)
	}
	if none := s.Call(t, "acl_revoke", map[string]any{"path": "/", "role": "Admin", "who": "audit@pbs"}); len(acctest.Strs(t, none["changes"], "changes")) != 0 || len(srv.Requests("PUT /access/acl")) != 0 {
		t.Errorf("taking away what is not there = %v", none)
	}

	granted := s.Call(t, "acl_grant", map[string]any{"path": "/datastore/backups", "role": "DatastoreReader", "who": "audit@pbs!reader"})
	body := sentBody(t, srv, "PUT /access/acl")
	if body["auth-id"] != "audit@pbs!reader" || body["role"] != "DatastoreReader" || body["path"] != "/datastore/backups" || body["delete"] != nil || !strings.Contains(acctest.Str(granted["note"]), "its user") {
		t.Errorf("granting = %v, sent %v", granted, body)
	}

	s.Call(t, "acl_revoke", map[string]any{"path": "/", "role": "Audit", "who": "audit@pbs"})
	if body := sentBody(t, srv, "PUT /access/acl"); !acctest.IsBool(body["delete"], true) || body["auth-id"] != "audit@pbs" {
		t.Errorf("taking away sent %v", body)
	}

	grants := acctest.Rows(t, s.Call(t, "acl_list", map[string]any{"who": "audit@pbs"})["grants"], "grants")
	if len(grants) != 1 || grants[0]["role"] != "Audit" || grants[0]["who_type"] != "user" {
		t.Errorf("acl_list = %v", grants)
	}
}

// What a token may do is read from the server, path by path, with only the privileges it has.
func TestPermissionsArePathByPath(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /access/permissions", `{"/datastore/backups":{"Datastore.Backup":true,"Datastore.Audit":true,"Datastore.Modify":false},"/":{"Sys.Audit":true}}`)
	s := session(t, srv, everything)

	perms := acctest.Rows(t, s.Call(t, "permission_list", map[string]any{"who": "audit@pbs!reader"})["permissions"], "permissions")
	if len(perms) != 2 || perms[0]["path"] != "/" || strings.Join(acctest.Strs(t, perms[1]["privileges"], "privileges"), ",") != "Datastore.Audit,Datastore.Backup" {
		t.Errorf("permission_list = %v", perms)
	}
	if got := srv.Last("GET /access/permissions").Query.Get("auth-id"); got != "audit@pbs!reader" {
		t.Errorf("asked about %q", got)
	}
}

// withPlaceForBackups is the stand-in for backup_token_create: a datastore with one namespace, and no user for the client yet.
func withPlaceForBackups(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /config/datastore", `[{"name":"backups","path":"/datastore/backups"}]`)
	srv.Answer("GET /admin/datastore/backups/namespace", `[{"ns":""},{"ns":"lab"}]`)
	srv.Answer("GET /access/users", `[{"userid":"admin@pbs"}]`)
	srv.Answer("GET /nodes/localhost/status", nodeStatus)
	srv.Answer("POST /access/users", "null")
	srv.Answer("POST /admin/datastore/backups/namespace", `"pve"`)
	srv.Answer("PUT /access/acl", "null")
	srv.Answer("POST /access/users/pve@pbs/token/backup", `{"tokenid":"pve@pbs!backup","value":"made-up-backup-secret"}`)

	return srv
}

// A backup client's user, namespace, token and roles are made in one call, each only when it is not there, and what the client signs in with
// is answered: the token, its secret, and the server's address and fingerprint.
func TestABackupTokenIsAllABackupClientNeeds(t *testing.T) {
	t.Parallel()

	srv := withPlaceForBackups(t)
	s := session(t, srv, everything)
	args := map[string]any{"datastore": "backups", "namespace": "pve", "user": "pve@pbs", "comment": "a made-up cluster"}

	dry := s.Call(t, "backup_token_create", with(args, "dry_run", true))
	if n := len(acctest.Strs(t, dry["changes"], "changes")); n != 5 || dry["secret"] != nil {
		t.Errorf("a dry run = %v", dry)
	}
	for _, call := range []string{"POST /access/users", "POST /admin/datastore/backups/namespace", "PUT /access/acl", "POST /access/users/pve@pbs/token/backup"} {
		if n := len(srv.Requests(call)); n != 0 {
			t.Errorf("a dry run sent %s", call)
		}
	}

	out := s.Call(t, "backup_token_create", args)
	if out["token"] != "pve@pbs!backup" || out["secret"] != "made-up-backup-secret" || out["server"] != "127.0.0.1" || out["namespace"] != "pve" {
		t.Errorf("backup_token_create = %v", out)
	}
	if fp := acctest.Str(out["fingerprint"]); fp != strings.ToUpper(fp) || !strings.HasPrefix(fp, "AB:CD") {
		t.Errorf("the fingerprint = %q", fp)
	}
	if body := sentBody(t, srv, "POST /access/users"); body["userid"] != "pve@pbs" || body["password"] != nil {
		t.Errorf("the user sent %v", body)
	}
	if body := sentBody(t, srv, "POST /admin/datastore/backups/namespace"); body["name"] != "pve" {
		t.Errorf("the namespace sent %v", body)
	}
	grants := srv.Requests("PUT /access/acl")
	if len(grants) != 2 || grants[0].Sent()["auth-id"] != "pve@pbs" || grants[1].Sent()["auth-id"] != "pve@pbs!backup" || grants[1].Sent()["path"] != "/datastore/backups/pve" || grants[1].Sent()["role"] != "DatastoreBackup" {
		t.Errorf("the roles sent %v", grants)
	}

	for says, args := range map[string]map[string]any{
		"only a user of the pbs realm": {"datastore": "backups", "user": "pve@pam"},
		"no namespace pve/a":           {"datastore": "backups", "namespace": "pve/a/b", "user": "pve@pbs"},
		"there is no datastore":        {"datastore": "gone", "user": "pve@pbs"},
	} {
		if msg := s.CallErr(t, "backup_token_create", args); !strings.Contains(msg, says) {
			t.Errorf("%v = %q, want it to say %q", args, msg, says)
		}
	}
}
