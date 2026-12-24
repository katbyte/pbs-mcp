package tools

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// withGroups is the stand-in with two groups in backups, a namespace old that has a vm/100 of its own, and the answers the upkeep calls give.
func withGroups(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := withStores(t)
	srv.Answer("GET /admin/datastore/backups/groups", `[{"backup-type":"vm","backup-id":"100","backup-count":2,"last-backup":1797720242,"owner":"writer@pbs!backup"},{"backup-type":"ct","backup-id":"200","backup-count":1,"last-backup":1797900000,"owner":"writer@pbs!backup"}]`)
	srv.AnswerWhen("GET /admin/datastore/backups/groups", "ns", "old", `[{"backup-type":"vm","backup-id":"100","backup-count":1,"last-backup":1790000000,"owner":"writer@pbs!backup"}]`)
	srv.AnswerWhen("GET /admin/datastore/backups/groups", "ns", "lab", `[]`)
	srv.Answer("GET /admin/datastore/backups/namespace", `[{"ns":""},{"ns":"lab"},{"ns":"old"}]`)
	srv.Answer("GET /admin/datastore/backups/snapshots", snapshotsAnswer)
	srv.AnswerWhen("GET /admin/datastore/backups/snapshots", "backup-id", "200", `[{"backup-type":"ct","backup-id":"200","backup-time":1797900000,"protected":true,"size":1048576,"files":[]}]`)
	srv.Answer("POST /admin/datastore/backups/prune", `[{"backup-type":"vm","backup-id":"100","backup-time":1797720242,"keep":true},{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"keep":false}]`)
	srv.Answer("POST /admin/datastore/backups/prune-datastore", `"`+storeJSON+`"`)
	srv.Answer("POST /admin/datastore/backups/change-owner", "null")
	srv.Answer("POST /admin/datastore/backups/move-group", `"`+storeJSON+`"`)
	srv.Answer("POST /admin/datastore/backups/move-namespace", `"`+storeJSON+`"`)
	srv.Answer("GET /admin/datastore/backups/group-notes", `"web server\nfront end"`)
	srv.Answer("PUT /admin/datastore/backups/group-notes", "null")
	srv.Answer("GET /admin/datastore/backups/notes", `""`)
	srv.Answer("PUT /admin/datastore/backups/notes", "null")
	srv.Answer("GET /admin/datastore/backups/files", `[{"filename":"root.pxar.didx","crypt-mode":"none","size":65760},{"filename":"index.json.blob","crypt-mode":"none","size":472}]`)
	srv.Answer("GET /admin/datastore/backups/catalog", `[{"filepath":"`+base64.StdEncoding.EncodeToString([]byte("root.pxar.didx/etc"))+`","leaf":false,"text":"etc","type":"d"},{"filepath":"`+base64.StdEncoding.EncodeToString([]byte("root.pxar.didx/data"))+`","leaf":true,"text":"data","type":"f"}]`)
	srv.Answer("POST /admin/datastore/backups/verify", `"`+verifyJSON+`"`)
	srv.Answer("GET /nodes/localhost/tasks/"+verifyUPID+"/status", `{"upid":"`+verifyJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"endtime":1797980770,"type":"verify","id":"backups","user":"admin@pbs!mcp","status":"stopped","exitstatus":"verification failed - please check the log for details"}`)
	srv.Answer("POST /pull", `"`+storeJSON+`"`)
	srv.Answer("DELETE /admin/datastore/backups/groups", `{"removed-groups":0,"removed-snapshots":0,"protected-snapshots":1}`)

	return srv
}

var vm100Group = map[string]any{"datastore": "backups", "backup_type": "vm", "backup_id": "100"}

// A group's prune says backup by backup what goes, and removes them only with confirm; a prune with no rule, or half a group, is refused.
func TestAPruneByHandSaysWhatGoesFirst(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)

	dry := s.Call(t, "backup_prune", with(vm100Group, "keep_last", 1))
	if goes := acctest.Strs(t, dry["would_go"], "would_go"); len(goes) != 1 || !strings.Contains(goes[0], "2026-12-11T14:40:00Z") || acctest.BoolOf(dry["removed"]) || len(acctest.Rows(t, dry["backups"], "backups")) != 2 {
		t.Errorf("without confirm = %v", dry)
	}
	if body := sentBody(t, srv, "POST /admin/datastore/backups/prune"); !acctest.IsBool(body["dry-run"], true) || body["keep-last"] != float64(1) {
		t.Errorf("without confirm sent %v", body)
	}
	if gone := s.Call(t, "backup_prune", with(with(vm100Group, "keep_last", 1), "confirm", true)); !acctest.BoolOf(gone["removed"]) || !acctest.IsBool(sentBody(t, srv, "POST /admin/datastore/backups/prune")["dry-run"], false) {
		t.Errorf("with confirm = %v", gone)
	}

	whole := s.Call(t, "backup_prune", map[string]any{"datastore": "backups", "keep_daily": 7, "max_depth": 0})
	if body := sentBody(t, srv, "POST /admin/datastore/backups/prune-datastore"); body["max-depth"] != float64(0) || !acctest.IsBool(body["dry-run"], true) || !strings.Contains(acctest.Str(whole["note"]), "task_log") {
		t.Errorf("a whole datastore = %v, sent %v", whole, body)
	}

	for says, args := range map[string]map[string]any{
		"at least one of keep_last": vm100Group,
		"go together":               {"datastore": "backups", "backup_type": "vm", "keep_last": 1},
		"there is no group vm/999":  {"datastore": "backups", "backup_type": "vm", "backup_id": "999", "keep_last": 1},
	} {
		if msg := s.CallErr(t, "backup_prune", args); !strings.Contains(msg, says) {
			t.Errorf("%v = %q, want it to say %q", args, msg, says)
		}
	}
}

// A group's owner changes and it moves; a move is refused to a namespace there is not, or onto a group of the same name unless merged.
func TestAGroupIsGivenAwayAndMoved(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)

	if same := s.Call(t, "backup_group_update", with(vm100Group, "owner", "writer@pbs!backup")); len(acctest.Strs(t, same["changes"], "changes")) != 0 || len(srv.Requests("POST /admin/datastore/backups/change-owner")) != 0 {
		t.Errorf("the owner it has = %v", same)
	}
	s.Call(t, "backup_group_update", with(with(vm100Group, "owner", "pve@pbs!backup"), "move_to", "lab"))
	if body := sentBody(t, srv, "POST /admin/datastore/backups/change-owner"); body["new-owner"] != "pve@pbs!backup" || body["backup-id"] != "100" {
		t.Errorf("the owner sent %v", body)
	}
	if body := sentBody(t, srv, "POST /admin/datastore/backups/move-group"); body["target-ns"] != "lab" || !acctest.IsBool(body["merge-group"], false) {
		t.Errorf("the move sent %v", body)
	}

	for says, to := range map[string]string{"no namespace gone": "gone", "merge puts the backups in it": "old"} {
		if msg := s.CallErr(t, "backup_group_update", with(vm100Group, "move_to", to)); !strings.Contains(msg, says) {
			t.Errorf("moving to %s = %q, want it to say %q", to, msg, says)
		}
	}
	s.Call(t, "backup_group_update", with(with(vm100Group, "move_to", "old"), "merge", true))
	if body := sentBody(t, srv, "POST /admin/datastore/backups/move-group"); !acctest.IsBool(body["merge-group"], true) {
		t.Errorf("a merge sent %v", body)
	}
}

// Notes are read line by line and written only when they change, the group's or one backup's.
func TestNotesAreReadAndWritten(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)

	if got := acctest.Strs(t, s.Call(t, "backup_notes_get", vm100Group)["lines"], "lines"); strings.Join(got, "|") != "web server|front end" {
		t.Errorf("the group's notes = %v", got)
	}
	if same := s.Call(t, "backup_notes_set", with(vm100Group, "notes", "web server\nfront end")); len(acctest.Strs(t, same["changes"], "changes")) != 0 || len(srv.Requests("PUT /admin/datastore/backups/group-notes")) != 0 {
		t.Errorf("the notes it has = %v", same)
	}

	s.Call(t, "backup_notes_set", with(with(vm100Group, "backup_time", "2026-12-22T09:24:02Z"), "notes", "kept for the move"))
	if body := sentBody(t, srv, "PUT /admin/datastore/backups/notes"); body["backup-time"] != float64(1797931442) || body["notes"] != "kept for the move" {
		t.Errorf("a backup's notes sent %v", body)
	}
	if got := acctest.Strs(t, s.Call(t, "backup_notes_get", with(vm100Group, "backup_time", "2026-12-22T09:24:02Z"))["lines"], "lines"); len(got) != 0 {
		t.Errorf("no notes read as %v", got)
	}
}

// A backup's files are listed, and inside its archive by a path the answer hands back.
func TestABackupsFilesAndWhatIsInThem(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)
	backup := with(vm100Group, "backup_time", "2026-12-19T22:44:02Z")

	files := acctest.Rows(t, s.Call(t, "backup_snapshot_files", backup)["files"], "files")
	if len(files) != 2 || files[0]["name"] != "root.pxar.didx" || acctest.Num(t, files[0]["size_bytes"], "size_bytes") != 65760 {
		t.Errorf("its files = %v", files)
	}

	entries := acctest.Rows(t, s.Call(t, "backup_snapshot_files", with(backup, "path", "/root.pxar.didx"))["entries"], "entries")
	if len(entries) != 2 || entries[0]["name"] != "data" || entries[0]["kind"] != "file" || entries[1]["path"] != "/root.pxar.didx/etc" || entries[1]["kind"] != "directory" {
		t.Errorf("inside = %v", entries)
	}
	if got, _ := base64.StdEncoding.DecodeString(srv.Last("GET /admin/datastore/backups/catalog").Query.Get("filepath")); string(got) != "/root.pxar.didx" {
		t.Errorf("asked for %q", got)
	}
}

// A verify that finds a bad backup says so as its answer, not as a failure of the tool.
func TestAVerifyThatFindsDamageSaysSo(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)

	out := s.Call(t, "backup_verify", map[string]any{"datastore": "backups", "skip_verified": true, "outdated_after_days": 30, "max_depth": 0})
	if !strings.Contains(acctest.Str(out["note"]), "failed to verify") || acctest.BoolOf(acctest.Object(t, out["task"], "task")["ok"]) {
		t.Errorf("backup_verify = %v", out)
	}
	if body := sentBody(t, srv, "POST /admin/datastore/backups/verify"); !acctest.IsBool(body["ignore-verified"], true) || body["outdated-after"] != float64(30) || body["max-depth"] != float64(0) {
		t.Errorf("sent %v", body)
	}
	if msg := s.CallErr(t, "backup_verify", map[string]any{"datastore": "backups", "backup_time": "2026-12-22T09:24:02Z"}); !strings.Contains(msg, "backup_time needs them") {
		t.Errorf("a time with no group = %q", msg)
	}
}

// A copy is pulled from another datastore here or pushed to a remote; a push with no remote, and a copy into itself, are refused.
func TestACopyByHand(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)

	s.Call(t, "datastore_sync", map[string]any{"direction": "pull", "datastore": "archive", "remote_datastore": "backups", "groups": []any{"type:vm"}, "transfer_last": 2})
	if body := sentBody(t, srv, "POST /pull"); body["store"] != "archive" || body["remote-store"] != "backups" || body["remote"] != nil || body["transfer-last"] != float64(2) {
		t.Errorf("sent %v", body)
	}
	for says, args := range map[string]map[string]any{
		"pull or push":           {"direction": "copy", "datastore": "archive", "remote_datastore": "backups"},
		"a push needs remote":    {"direction": "push", "datastore": "archive", "remote_datastore": "backups"},
		"not copied into itself": {"direction": "pull", "datastore": "backups", "remote_datastore": "backups"},
	} {
		if msg := s.CallErr(t, "datastore_sync", args); !strings.Contains(msg, says) {
			t.Errorf("%v = %q, want it to say %q", args, msg, says)
		}
	}
}

// A group's removal counts what goes and what protection keeps; a namespace moves only somewhere outside itself.
func TestAGroupGoesAndANamespaceMoves(t *testing.T) {
	t.Parallel()

	srv := withGroups(t)
	s := session(t, srv, everything)
	ct200 := map[string]any{"datastore": "backups", "backup_type": "ct", "backup_id": "200"}

	kept := s.Call(t, "backup_group_delete", ct200)
	if !strings.Contains(acctest.Strs(t, kept["would_go"], "would_go")[0], "0 backups") || !strings.Contains(acctest.Str(kept["note"]), "1 protected") {
		t.Errorf("without confirm = %v", kept)
	}
	gone := s.Call(t, "backup_group_delete", with(ct200, "confirm", true))
	if q := srv.Last("DELETE /admin/datastore/backups/groups").Query; q.Get("error-on-protected") != "false" || acctest.NumOr0(gone["kept_protected"]) != 1 {
		t.Errorf("with confirm = %v, sent %v", gone, q)
	}

	if msg := s.CallErr(t, "namespace_move", map[string]any{"datastore": "backups", "namespace": "lab", "to": "lab/inner"}); !strings.Contains(msg, "into itself") {
		t.Errorf("into itself = %q", msg)
	}
	s.Call(t, "namespace_move", map[string]any{"datastore": "backups", "namespace": "lab", "to": "old/lab"})
	if body := sentBody(t, srv, "POST /admin/datastore/backups/move-namespace"); body["target-ns"] != "old/lab" || !acctest.IsBool(body["delete-source"], true) {
		t.Errorf("sent %v", body)
	}
}
