package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// byField is a list tool's rows, by the value of one of their fields.
func byField(t *testing.T, out map[string]any, field, key string) map[string]map[string]any {
	t.Helper()

	rows := map[string]map[string]any{}
	for _, row := range acctest.Rows(t, out[field], field) {
		rows[acctest.Str(row[key])] = row
	}

	return rows
}

// tapeUPID is the task a tape call starts.
const tapeUPID = `UPID:pbs-test:00000003:0D0918F9:00000022:6B2B025F:tape:vtape:admin@pbs!mcp:`

// withTapes is the stand-in with a virtual drive, two tapes in a pool, one of them holding a media set, and a key the pool encrypts with.
func withTapes(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /tape/media/list", `[{"label-text":"vt0001","uuid":"u1","pool":"pool-lab","status":"full","location":"online-vtape","media-set-name":"set one","media-set-uuid":"s1","seq-nr":0,"expired":false,"catalog":true,"ctime":1797983886},{"label-text":"vt0002","uuid":"u2","pool":"pool-lab","status":"writable","location":"vault-offsite","expired":false,"catalog":true,"ctime":1797983886}]`)
	srv.Answer("GET /tape/drive/vtape/inventory", `[{"label-text":"vt0001","uuid":"u1"},{"label-text":"vt0003"}]`)
	srv.Answer("GET /tape/media/content", `[{"label-text":"vt0001","uuid":"u1","media-set-name":"set one","media-set-uuid":"s1","media-set-ctime":1797983905,"seq-nr":0,"pool":"pool-lab","snapshot":"vm/100/2026-12-21T11:56:15Z","store":"backups","backup-time":1797854175},{"label-text":"vt0001","uuid":"u1","media-set-name":"set one","media-set-uuid":"s1","media-set-ctime":1797983905,"seq-nr":0,"pool":"pool-lab","snapshot":"ns/lab/ct/200/2026-12-22T11:56:15Z","store":"backups","backup-time":1797940575}]`)
	srv.Answer("GET /tape/media/media-sets", `[{"media-set-name":"set one","media-set-uuid":"s1","media-set-ctime":1797983905,"pool":"pool-lab"}]`)
	srv.Answer("GET /tape/drive/vtape/read-label", `{"label-text":"vt0001","uuid":"u1","ctime":1797983886,"pool":"pool-lab","media-set-uuid":"s1","media-set-ctime":1797983905,"seq-nr":0}`)
	srv.Answer("GET /config/tape-encryption-keys", `[{"fingerprint":"24:ff","hint":"the lab one","kdf":"scrypt","created":1797988962,"modified":1797988962}]`)
	srv.Answer("GET /config/media-pool", `[{"name":"pool-lab","encrypt":"24:ff"},{"name":"pool-plain"}]`)
	srv.Answer("GET /tape/backup", `[{"id":"tape-weekly","store":"backups","pool":"pool-lab","drive":"vtape","eject-media":false,"export-media-set":false,"latest-only":false,"last-run-upid":"`+tapeUPID+`"}]`)
	for _, call := range []string{"POST /tape/drive/vtape/label-media", "POST /tape/drive/vtape/format-media", "POST /tape/backup", "POST /tape/restore", "POST /tape/drive/vtape/rewind"} {
		srv.Answer(call, `"`+tapeUPID+`"`)
	}
	srv.Answer("GET /nodes/localhost/tasks/"+tapeUPID+"/status", `{"upid":"`+tapeUPID+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"endtime":1797980766,"type":"tape","id":"vtape","user":"admin@pbs!mcp","status":"stopped","exitstatus":"OK"}`)
	srv.Answer("POST /tape/media/list/u1/status", `null`)
	srv.Answer("POST /tape/media/move", `null`)
	srv.Answer("POST /config/tape-encryption-keys", `"9a:bc"`)

	return srv
}

// Tapes are listed with where they are, those in a drive's changer with whether the server knows them, and what is on tape newest first.
func TestTapesAndWhatIsOnThemAreListed(t *testing.T) {
	t.Parallel()

	srv := withTapes(t)
	s := session(t, srv, everything)

	tapes := byField(t, s.Call(t, "tape_media_list", nil), "tapes", "label")
	if tapes["vt0001"]["media_set_uuid"] != "s1" || tapes["vt0002"]["location"] != "vault-offsite" {
		t.Errorf("tape_media_list = %v", tapes)
	}
	if in := byField(t, s.Call(t, "tape_media_list", map[string]any{"drive": "vtape"}), "in_drive", "label"); !acctest.BoolOf(in["vt0001"]["known"]) || acctest.BoolOf(in["vt0003"]["known"]) {
		t.Errorf("in the drive = %v", in)
	}
	if on := acctest.Rows(t, s.Call(t, "tape_media_content", map[string]any{"pool": "pool-lab"})["backups"], "backups"); len(on) != 2 || on[0]["backup"] != "ns/lab/ct/200/2026-12-22T11:56:15Z" {
		t.Errorf("tape_media_content = %v", on)
	}
}

// A tape is labelled once; an erase looks at the tape in the drive first, refuses another than the one named, and is quick unless asked otherwise.
func TestATapeIsLabelledAndErased(t *testing.T) {
	t.Parallel()

	srv := withTapes(t)
	s := session(t, srv, everything)

	if msg := s.CallErr(t, "tape_label", map[string]any{"drive": "vtape", "label": "vt0001"}); !strings.Contains(msg, "already") {
		t.Errorf("a label there is = %q", msg)
	}
	s.Call(t, "tape_label", map[string]any{"drive": "vtape", "label": "vt0003", "pool": "pool-lab"})
	if body := sentBody(t, srv, "POST /tape/drive/vtape/label-media"); body["label-text"] != "vt0003" || body["pool"] != "pool-lab" {
		t.Errorf("sent %v", body)
	}

	if kept := s.Call(t, "tape_format", map[string]any{"drive": "vtape"}); !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), "media set of the pool pool-lab") {
		t.Errorf("without confirm = %v", kept)
	}
	if msg := s.CallErr(t, "tape_format", map[string]any{"drive": "vtape", "label": "vt0002", "confirm": true}); !strings.Contains(msg, "is vt0001, not vt0002") {
		t.Errorf("another tape than the one in the drive = %q", msg)
	}
	s.Call(t, "tape_format", map[string]any{"drive": "vtape", "label": "vt0001", "confirm": true})
	if body := sentBody(t, srv, "POST /tape/drive/vtape/format-media"); !acctest.IsBool(body["fast"], true) {
		t.Errorf("an erase not asked to be full sent %v", body)
	}
	s.Call(t, "tape_format", map[string]any{"drive": "vtape", "full": true, "confirm": true})
	if body := sentBody(t, srv, "POST /tape/drive/vtape/format-media"); !acctest.IsBool(body["fast"], false) {
		t.Errorf("a full erase sent %v", body)
	}
}

// A backup to tape sends a depth of 0 as 0; a restore finds its media set by name and maps datastores; a job running already is not run again.
func TestBackupsGoToTapeAndComeBack(t *testing.T) {
	t.Parallel()

	srv := withTapes(t)
	s := session(t, srv, everything)

	s.Call(t, "tape_backup", map[string]any{"datastore": "backups", "namespace": "lab", "max_depth": 0, "pool": "pool-lab", "drive": "vtape"})
	if body := sentBody(t, srv, "POST /tape/backup"); body["max-depth"] != float64(0) || body["ns"] != "lab" {
		t.Errorf("sent %v", body)
	}
	s.Call(t, "tape_restore", map[string]any{"media_set": "set one", "drive": "vtape", "datastore": "lab", "map": []string{"backups=archive"}, "backups": []string{"backups:vm/100/2026-12-21T11:56:15Z"}})
	if body := sentBody(t, srv, "POST /tape/restore"); body["media-set"] != "s1" || body["store"] != "backups=archive,lab" || len(acctest.Strs(t, body["snapshots"], "snapshots")) != 1 {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "tape_restore", map[string]any{"media_set": "set two", "drive": "vtape", "datastore": "lab"}); !strings.Contains(msg, "set one") {
		t.Errorf("a media set there is not = %q", msg)
	}
	if msg := s.CallErr(t, "tape_backup_job_run", map[string]any{"id": "tape-weekly"}); !strings.Contains(msg, "running now") {
		t.Errorf("a job running already = %q", msg)
	}
	if out := s.Call(t, "tape_drive_control", map[string]any{"drive": "vtape", "action": "rewind"}); acctest.Strs(t, out["changes"], "changes")[0] != "rewound the tape in vtape" {
		t.Errorf("tape_drive_control = %v", out)
	}
}

// A tape is marked and brought back by what is given alone; one holding a media set is forgotten only with force, saying what goes with it.
func TestATapeIsMarkedAndForgotten(t *testing.T) {
	t.Parallel()

	srv := withTapes(t)
	s := session(t, srv, everything)

	if out := s.Call(t, "tape_media_update", map[string]any{"label": "vt0001", "status": "full"}); len(acctest.Strs(t, out["changes"], "changes")) != 0 {
		t.Errorf("marking a full tape full = %v", out)
	}
	s.Call(t, "tape_media_update", map[string]any{"label": "vt0001", "status": "damaged", "vault": "offsite"})
	if body := sentBody(t, srv, "POST /tape/media/list/u1/status"); body["status"] != "damaged" {
		t.Errorf("sent %v", body)
	}
	if body := sentBody(t, srv, "POST /tape/media/move"); body["vault-name"] != "offsite" || body["label-text"] != "vt0001" {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "tape_media_update", map[string]any{"label": "vt0001"}); !strings.Contains(msg, "nothing else to change") {
		t.Errorf("nothing to change = %q", msg)
	}

	if msg := s.CallErr(t, "tape_media_delete", map[string]any{"label": "vt0001", "confirm": true}); !strings.Contains(msg, "give force") {
		t.Errorf("forgetting a tape in a media set = %q", msg)
	}
	if kept := s.Call(t, "tape_media_delete", map[string]any{"label": "vt0001", "force": true}); !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), "the 2 backups on it") {
		t.Errorf("without confirm = %v", kept)
	}
	if n := len(srv.Requests("GET /tape/media/destroy")); n != 0 {
		t.Errorf("without confirm %d removals were sent", n)
	}
}

// A tape key's password comes from a file and its hint may not hold it; a key a pool uses stays.
func TestATapeKeysPasswordStaysOutOfTheChat(t *testing.T) {
	t.Parallel()

	srv := withTapes(t)
	s := session(t, srv, everything)
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("made-up-tape-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if msg := s.CallErr(t, "tape_key_create", map[string]any{"password_file": pw, "hint": "it is made-up-tape-password"}); !strings.Contains(msg, "hint has the password") {
		t.Errorf("a hint with the password = %q", msg)
	}
	if out := s.Call(t, "tape_key_create", map[string]any{"password_file": pw, "hint": "the lab one"}); out["fingerprint"] != "9a:bc" {
		t.Errorf("tape_key_create = %v", out)
	}
	if body := sentBody(t, srv, "POST /config/tape-encryption-keys"); body["password"] != "made-up-tape-password" {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "tape_key_create", map[string]any{"password_file": filepath.Join(t.TempDir(), "none"), "hint": "x"}); !strings.Contains(msg, "password_file") {
		t.Errorf("no password file = %q", msg)
	}
	if msg := s.CallErr(t, "tape_key_delete", map[string]any{"fingerprint": "24:FF", "confirm": true}); !strings.Contains(msg, "pool-lab") {
		t.Errorf("removing a key a pool uses = %q", msg)
	}

	// a key is read back only from a tape written with one the server does not have
	if msg := s.CallErr(t, "tape_key_restore", map[string]any{"drive": "vtape", "password_file": pw}); !strings.Contains(msg, "vt0001, was written without a key") {
		t.Errorf("a tape with no key = %q", msg)
	}
	srv.Answer("GET /tape/drive/vtape/read-label", `{"label-text":"vt0001","uuid":"u1","ctime":1797983886,"pool":"pool-lab","media-set-uuid":"s1","media-set-ctime":1797983905,"seq-nr":0,"encryption-key-fingerprint":"24:ff"}`)
	if out := s.Call(t, "tape_key_restore", map[string]any{"drive": "vtape", "password_file": pw}); len(acctest.Strs(t, out["changes"], "changes")) != 0 || !strings.Contains(acctest.Str(out["note"]), "24:FF already") {
		t.Errorf("a key the server has = %v", out)
	}
	srv.Answer("GET /tape/drive/vtape/read-label", `{"label-text":"vt0001","uuid":"u1","ctime":1797983886,"pool":"pool-lab","media-set-uuid":"s1","media-set-ctime":1797983905,"seq-nr":0,"encryption-key-fingerprint":"7e:01"}`)
	srv.Answer("POST /tape/drive/vtape/restore-key", `null`)
	if out := s.Call(t, "tape_key_restore", map[string]any{"drive": "vtape", "password_file": pw}); strings.Join(acctest.Strs(t, out["changes"], "changes"), "") != "read the tape key 7E:01 from the tape in vtape" {
		t.Errorf("a key read back = %v", out)
	}
	if body := sentBody(t, srv, "POST /tape/drive/vtape/restore-key"); body["password"] != "made-up-tape-password" {
		t.Errorf("sent %v", body)
	}
}
