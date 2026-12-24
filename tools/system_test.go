package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// serviceUPID is the task that restarts a service.
const serviceUPID = `UPID:pbs-test:00000002:0D0918F9:00000021:6B2B025E:srvrestart:proxmox-backup-proxy:admin@pbs!mcp:`

// withSystem is the stand-in's own upkeep: its log, its package sources, its certificate, its keys and its second factors.
func withSystem(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /nodes/localhost/syslog", `[{"n":1,"t":"started the proxy"},{"n":2,"t":"started the API"}]`)
	srv.Answer("GET /nodes/localhost/access-log", `{"entries":[{"time":1797980765,"auth-id":"audit@pbs!reader","client":"192.0.2.10","method":"POST","uri":"/api2/json/admin/datastore/backups/namespace","status":403,"user-agent":"curl"}],"next-cursor":"c2","head-cursor":"c9","complete":false}`)
	srv.Answer("GET /nodes/localhost/apt/repositories", `{"digest":"d1","errors":[{"path":"/etc/apt/sources.list","error":"bad line 3"}],"infos":[],"files":[{"path":"/etc/apt/sources.list.d/pbs.sources","file-type":"sources","digest":[1,2],"repositories":[{"Enabled":true,"Types":["deb"],"URIs":["http://download.proxmox.com/debian/pbs"],"Suites":["trixie"],"Components":["pbs-no-subscription"],"FileType":"sources","Options":[]}]}],"standard-repos":[{"handle":"enterprise","name":"Enterprise","description":"for subscribers","status":false},{"handle":"no-subscription","name":"No-Subscription","description":"for tests","status":true},{"handle":"test","name":"Test","description":"newest"}]}`)
	srv.Answer("PUT /nodes/localhost/apt/repositories", `null`)
	srv.Answer("POST /nodes/localhost/apt/repositories", `null`)
	srv.Answer("GET /nodes/localhost/certificates/info", `[{"filename":"proxy.pem","fingerprint":"aa:bb:cc","subject":"CN=pbs.example.net","issuer":"CN=pbs.example.net","notbefore":1797980765,"notafter":1829516765,"san":["pbs.example.net"],"public-key-type":"rsaEncryption","public-key-bits":4096,"pem":"-----BEGIN CERTIFICATE-----"}]`)
	srv.Answer("POST /nodes/localhost/certificates/custom", `[]`)
	srv.Answer("GET /nodes/localhost/subscription", `{"status":"notfound"}`)
	srv.Answer("POST /nodes/localhost/services/proxmox-backup-proxy/restart", `"`+serviceUPID+`"`)
	srv.Answer("GET /nodes/localhost/tasks/"+serviceUPID+"/status", `{"upid":"`+serviceUPID+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"endtime":1797980766,"type":"srvrestart","id":"proxmox-backup-proxy","user":"admin@pbs!mcp","status":"stopped","exitstatus":"OK"}`)
	srv.Answer("GET /config/encryption-keys", `[{"id":"key-lab","fingerprint":"5b:6d","created":1797983820,"kdf":"none","modified":1797983820},{"id":"key-old","fingerprint":"7c:8e","created":1797983820,"kdf":"scrypt","modified":1797983820,"archived-at":1797990000}]`)
	srv.Answer("GET /config/sync", `[{"id":"push-offsite","store":"backups","remote":"offsite","remote-store":"backups","active-encryption-key":"key-lab"}]`)
	srv.Answer("POST /config/encryption-keys", `{"created":"2026-12-23T01:13:56+00:00","data":"bWFkZS11cA==","fingerprint":"75:06","kdf":null,"modified":"2026-12-23T01:13:56+00:00"}`)
	srv.Answer("POST /config/encryption-keys/key-old", `null`)
	srv.Answer("DELETE /config/encryption-keys/key-old", `null`)
	srv.Answer("GET /access/tfa", `[{"userid":"audit@pbs","entries":[{"id":"recovery","type":"recovery","created":1797983820}],"totp-locked":true},{"userid":"ops@pbs","entries":[{"id":"t1","type":"totp","description":"phone","created":1797983820,"enable":false}],"totp-locked":false}]`)
	srv.Answer("PUT /access/users/audit@pbs/unlock-tfa", `true`)
	srv.Fail("POST /config/notifications/targets/mail-ops/test", 400, "could not test target: no recipients provided for the mail")

	return srv
}

// A log page that is full has another after it, and the server's "nothing here" is no line at all; an access log page has the cursor to the next.
func TestTheServersLogsArePaged(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)

	if out := s.Call(t, "server_log", map[string]any{"limit": 2, "service": "proxmox-backup-proxy"}); acctest.NumOr0(out["next_offset"]) != 2 || len(acctest.Strs(t, out["lines"], "lines")) != 2 {
		t.Errorf("a full page = %v", out)
	}
	if q := srv.Last("GET /nodes/localhost/syslog").Query; q.Get("limit") != "2" || q.Get("start") != "0" || q.Get("service") != "proxmox-backup-proxy" {
		t.Errorf("asked with %v", q)
	}
	srv.Answer("GET /nodes/localhost/syslog", `[{"n":1,"t":"-- No entries --"}]`)
	if out := s.Call(t, "server_log", nil); len(acctest.Strs(t, out["lines"], "lines")) != 0 || out["next_offset"] != nil {
		t.Errorf("an empty log = %v", out)
	}

	out := s.Call(t, "server_access_log", map[string]any{"min_status": 400, "since": "2026-12-22T00:00:00Z", "who": "audit@pbs"})
	if q := srv.Last("GET /nodes/localhost/access-log").Query; q.Get("min-status") != "400" || q.Get("since") != "1797897600" || q.Get("auth-id") != "audit@pbs" {
		t.Errorf("asked with %v", q)
	}
	if reqs := acctest.Rows(t, out["requests"], "requests"); len(reqs) != 1 || reqs[0]["who"] != "audit@pbs!reader" || acctest.NumOr0(reqs[0]["status"]) != 403 || out["next"] != "c2" {
		t.Errorf("server_access_log = %v", out)
	}
	if msg := s.CallErr(t, "server_access_log", map[string]any{"since": "yesterday-ish"}); !strings.Contains(msg, "since") {
		t.Errorf("a time that is not = %q", msg)
	}
}

// A service is restarted by a task the tool follows; an action there is not, or a dry run, sends nothing, and stopping the proxy is warned of.
func TestAServiceIsRestarted(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)

	if msg := s.CallErr(t, "service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "kick"}); !strings.Contains(msg, "start, stop, restart or reload") {
		t.Errorf("an action there is not = %q", msg)
	}
	if dry := s.Call(t, "service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "stop", "dry_run": true}); !strings.Contains(acctest.Str(dry["note"]), "cuts off every backup client") || acctest.Strs(t, dry["changes"], "changes")[0] != "would stop proxmox-backup-proxy" {
		t.Errorf("a dry run of a stop = %v", dry)
	}
	out := s.Call(t, "service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "restart"})
	if task := acctest.Object(t, out["task"], "task"); !acctest.BoolOf(task["ok"]) || acctest.Strs(t, out["changes"], "changes")[0] != "restarted proxmox-backup-proxy" {
		t.Errorf("service_control = %v", out)
	}
	if n := len(srv.Requests("POST /nodes/localhost/services/proxmox-backup-proxy/stop")); n != 0 {
		t.Errorf("a dry run sent %d stops", n)
	}
}

// Proxmox's own repositories are set up by handle, and one in the package sources turned off by its file and place in it: the first place, 0,
// sent as 0 and not left out.
func TestRepositoriesAreSetUpAndTurnedOff(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)

	repos := s.Call(t, "apt_repository_list", nil)
	if std := acctest.Rows(t, repos["standard"], "standard"); len(std) != 3 || !acctest.IsBool(std[0]["configured"], false) || !acctest.IsBool(std[1]["configured"], true) || std[2]["configured"] != nil {
		t.Errorf("the standard repositories = %v", std)
	}
	if p := acctest.Strs(t, repos["problems"], "problems"); len(p) != 1 || p[0] != "/etc/apt/sources.list: bad line 3" {
		t.Errorf("the problems = %v", p)
	}

	if out := s.Call(t, "apt_repository_add", map[string]any{"handle": "no-subscription"}); len(acctest.Strs(t, out["changes"], "changes")) != 0 || !strings.Contains(acctest.Str(out["note"]), "already") {
		t.Errorf("one set up already = %v", out)
	}
	s.Call(t, "apt_repository_add", map[string]any{"handle": "test"})
	if body := sentBody(t, srv, "PUT /nodes/localhost/apt/repositories"); body["handle"] != "test" || body["digest"] != "d1" {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "apt_repository_add", map[string]any{"handle": "nightly"}); !strings.Contains(msg, "enterprise, no-subscription or test") {
		t.Errorf("a handle there is not = %q", msg)
	}

	s.Call(t, "apt_repository_set", map[string]any{"file": "/etc/apt/sources.list.d/pbs.sources", "index": 0, "enabled": false})
	if body := sentBody(t, srv, "POST /nodes/localhost/apt/repositories"); body["index"] != float64(0) || !acctest.IsBool(body["enabled"], false) || body["path"] != "/etc/apt/sources.list.d/pbs.sources" {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "apt_repository_set", map[string]any{"file": "/etc/apt/sources.list.d/pbs.sources", "index": 1, "enabled": false}); !strings.Contains(msg, "no repository 1") {
		t.Errorf("a place there is not = %q", msg)
	}
}

// A certificate given is sent with its key read from a file, and the answer gives the fingerprint the clients need; removing one says what goes.
func TestACertificateIsGivenAndItsFingerprintSaid(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)
	key := filepath.Join(t.TempDir(), "proxy.key")
	if err := os.WriteFile(key, []byte("-----BEGIN PRIVATE KEY-----\nmade-up\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := s.Call(t, "certificate_upload", map[string]any{"certificates": "-----BEGIN CERTIFICATE-----\nmade-up\n", "key_file": key})
	if body := sentBody(t, srv, "POST /nodes/localhost/certificates/custom"); !strings.Contains(acctest.Str(body["key"]), "made-up") || !acctest.IsBool(body["force"], true) {
		t.Errorf("sent %v", body)
	}
	if !strings.Contains(acctest.Str(out["note"]), "AA:BB:CC") {
		t.Errorf("certificate_upload = %v", out)
	}
	if kept := s.Call(t, "certificate_delete", nil); acctest.BoolOf(kept["removed"]) || !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), "AA:BB:CC") {
		t.Errorf("without confirm = %v", kept)
	}
	if n := len(srv.Requests("DELETE /nodes/localhost/certificates/custom")); n != 0 {
		t.Errorf("without confirm, %d removals were sent", n)
	}
	if msg := s.CallErr(t, "certificate_upload", map[string]any{"key_file": key}); !strings.Contains(msg, "PEM") {
		t.Errorf("no certificate = %q", msg)
	}
	if msg := s.CallErr(t, "subscription_delete", nil); !strings.Contains(msg, "no subscription key") {
		t.Errorf("no key to remove = %q", msg)
	}
}

// A new key's copy goes into the file asked for and never into the answer; a key in use is not archived, and one not archived is not removed.
func TestAnEncryptionKeyIsKeptArchivedAndRemoved(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)

	if keys := acctest.Rows(t, s.Call(t, "encryption_key_list", nil)["keys"], "keys"); len(keys) != 1 || acctest.Strs(t, keys[0]["used_by"], "used_by")[0] != "push-offsite" {
		t.Errorf("the keys in use = %v", keys)
	}
	if keys := acctest.Rows(t, s.Call(t, "encryption_key_list", map[string]any{"archived": true})["keys"], "keys"); len(keys) != 2 || !acctest.BoolOf(keys[1]["password"]) {
		t.Errorf("every key = %v", keys)
	}

	file := filepath.Join(t.TempDir(), "key-new.json")
	out := s.Call(t, "encryption_key_create", map[string]any{"id": "key-new", "secret_file": file})
	kept, err := os.ReadFile(filepath.Clean(file))
	if err != nil || !strings.Contains(string(kept), "bWFkZS11cA==") {
		t.Errorf("the copy = %q, %v", kept, err)
	}
	if said, _ := json.Marshal(out); strings.Contains(string(said), "bWFkZS11cA==") || out["secret_file"] != file {
		t.Errorf("encryption_key_create = %v", out)
	}
	if msg := s.CallErr(t, "encryption_key_create", map[string]any{"id": "key-lab"}); !strings.Contains(msg, "already") {
		t.Errorf("a key there is = %q", msg)
	}

	if msg := s.CallErr(t, "encryption_key_archive", map[string]any{"id": "key-lab"}); !strings.Contains(msg, "push-offsite") {
		t.Errorf("archiving a key in use = %q", msg)
	}
	if out := s.Call(t, "encryption_key_archive", map[string]any{"id": "key-old"}); !strings.Contains(acctest.Str(out["note"]), "archived already") {
		t.Errorf("archiving what is archived = %v", out)
	}
	s.Call(t, "encryption_key_archive", map[string]any{"id": "key-old", "undo": true})
	if n := len(srv.Requests("POST /config/encryption-keys/key-old")); n != 1 {
		t.Errorf("bringing it back sent %d", n)
	}

	if msg := s.CallErr(t, "encryption_key_delete", map[string]any{"id": "key-lab", "confirm": true}); !strings.Contains(msg, "archive it first") {
		t.Errorf("removing a key in use = %q", msg)
	}
	if msg := s.CallErr(t, "encryption_key_delete", map[string]any{"id": "key-gone", "confirm": true}); !strings.Contains(msg, "key-lab or key-old") {
		t.Errorf("removing a key there is not = %q", msg)
	}
	if gone := s.Call(t, "encryption_key_delete", map[string]any{"id": "key-old", "confirm": true}); !acctest.BoolOf(gone["removed"]) {
		t.Errorf("removing an archived key = %v", gone)
	}
}

// Second factors are listed with who is locked out, and unlocking one not locked sends nothing.
func TestALockedOutUserIsLetBackIn(t *testing.T) {
	t.Parallel()

	srv := withSystem(t)
	s := session(t, srv, everything)

	users := acctest.Rows(t, s.Call(t, "tfa_list", nil)["users"], "users")
	if len(users) != 2 || !acctest.BoolOf(users[0]["codes_locked"]) || acctest.BoolOf(acctest.Rows(t, users[1]["factors"], "factors")[0]["enabled"]) || !acctest.BoolOf(acctest.Rows(t, users[0]["factors"], "factors")[0]["enabled"]) {
		t.Errorf("tfa_list = %v", users)
	}
	if out := s.Call(t, "user_unlock", map[string]any{"user": "ops@pbs"}); !strings.Contains(acctest.Str(out["note"]), "not locked") {
		t.Errorf("one not locked = %v", out)
	}
	s.Call(t, "user_unlock", map[string]any{"user": "audit@pbs"})
	if n := len(srv.Requests("PUT /access/users/audit@pbs/unlock-tfa")); n != 1 {
		t.Errorf("%d unlocks sent", n)
	}
	if msg := s.CallErr(t, "user_unlock", map[string]any{"user": "nobody@pbs"}); !strings.Contains(msg, "no second factor") {
		t.Errorf("one with no second factor = %q", msg)
	}
	if msg := s.CallErr(t, "notification_target_test", map[string]any{"name": "mail-ops"}); !strings.Contains(msg, "no recipients") {
		t.Errorf("a test that fails = %q", msg)
	}
}

// A push encrypts with the one key asked for; a pull decrypts with each.
func TestACopyIsEncryptedOnTheWayOut(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	srv.Answer("POST /push", `"`+storeJSON+`"`)
	srv.Answer("POST /pull", `"`+storeJSON+`"`)
	s := session(t, srv, everything)

	s.Call(t, "datastore_sync", map[string]any{"direction": "push", "datastore": "backups", "remote": "offsite", "remote_datastore": "backups", "keys": []string{"key-lab"}, "verified_only": true})
	if body := sentBody(t, srv, "POST /push"); body["encryption-key"] != "key-lab" || !acctest.IsBool(body["verified-only"], true) {
		t.Errorf("sent %v", body)
	}
	s.Call(t, "datastore_sync", map[string]any{"direction": "pull", "datastore": "archive", "remote": "offsite", "remote_datastore": "backups", "keys": []string{"key-lab", "key-old"}})
	if body := sentBody(t, srv, "POST /pull"); len(acctest.Strs(t, body["decryption-keys"], "decryption-keys")) != 2 {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "datastore_sync", map[string]any{"direction": "push", "datastore": "backups", "remote": "offsite", "remote_datastore": "backups", "keys": []string{"a", "b"}}); !strings.Contains(msg, "one key") {
		t.Errorf("two keys on a push = %q", msg)
	}
}
