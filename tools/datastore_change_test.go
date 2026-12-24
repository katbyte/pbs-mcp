package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

const (
	// storeUPID is the task that makes or removes a datastore, as a Go string and as the server writes it in JSON
	storeUPID = `UPID:pbs-test:00000001:0D0918F9:00000020:6B2B025D:create-datastore:lab:admin@pbs!mcp:`
	storeJSON = storeUPID
)

// withStores is the stand-in with one datastore, the jobs that use it, and one of its namespaces holding backups.
func withStores(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /config/datastore", `[{"name":"backups","path":"/datastore/backups"}]`)
	srv.Answer("GET /config/verify", `[{"id":"verify-all","store":"backups"}]`)
	srv.Answer("GET /config/prune", `[{"id":"prune-daily","store":"backups","schedule":"daily"}]`)
	srv.Answer("GET /config/sync", `[{"id":"copy-local","store":"archive","remote-store":"backups"},{"id":"copy-offsite","store":"archive","remote":"offsite","remote-store":"backups"}]`)
	srv.Answer("GET /config/tape-backup-job", `[]`)
	srv.Answer("GET /admin/datastore/backups/groups", `[{"backup-type":"vm","backup-id":"100","backup-count":3,"last-backup":1797720242}]`)
	srv.Answer("GET /admin/datastore/backups/namespace", `[{"ns":""},{"ns":"pve"},{"ns":"pve/a"}]`)
	srv.AnswerWhen("GET /admin/datastore/backups/groups", "ns", "pve", `[]`)
	srv.AnswerWhen("GET /admin/datastore/backups/groups", "ns", "pve/a", `[{"backup-type":"ct","backup-id":"200","backup-count":2,"last-backup":1797720242}]`)
	srv.Answer("POST /config/datastore", `"`+storeJSON+`"`)
	srv.Answer("DELETE /config/datastore/backups", `"`+storeJSON+`"`)
	srv.Answer("GET /nodes/localhost/tasks/"+storeUPID+"/status", `{"upid":"`+storeJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"endtime":1797980770,"type":"create-datastore","id":"lab","user":"admin@pbs!mcp","status":"stopped","exitstatus":"OK"}`)
	srv.Answer("GET /config/datastore/lab", `{"name":"lab","path":"/datastore/lab","gc-schedule":"daily","digest":"abc"}`)
	srv.Answer("POST /admin/datastore/backups/namespace", `"pve/b"`)
	srv.Answer("DELETE /admin/datastore/backups/namespace", `{"removed-groups":1,"removed-snapshots":2,"protected-snapshots":0}`)

	return srv
}

// A datastore is made by a task the tool waits for, then read back; one whose name or folder is taken is refused before anything is sent.
func TestADatastoreIsMadeAndReadBack(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	s := session(t, srv, everything)
	args := map[string]any{"datastore": "lab", "path": "/datastore/lab", "settings": map[string]any{"gc-schedule": "daily"}}

	if dry := s.Call(t, "datastore_create", with(args, "dry_run", true)); !acctest.BoolOf(dry["dry_run"]) || len(srv.Requests("POST /config/datastore")) != 0 {
		t.Errorf("a dry run = %v", dry)
	}
	out := s.Call(t, "datastore_create", args)
	if body := sentBody(t, srv, "POST /config/datastore"); body["name"] != "lab" || body["path"] != "/datastore/lab" || body["gc-schedule"] != "daily" {
		t.Errorf("sent %v", body)
	}
	if task := acctest.Object(t, out["task"], "task"); !acctest.BoolOf(task["ok"]) || acctest.Object(t, out["settings"], "settings")["gc-schedule"] != "daily" {
		t.Errorf("datastore_create = %v", out)
	}

	for says, args := range map[string]map[string]any{
		"there is a datastore \"backups\" already": {"datastore": "backups", "path": "/datastore/x"},
		"keeps its backups in /datastore/backups":  {"datastore": "x", "path": "/datastore/backups"},
		"nope": {"datastore": "x", "path": "/datastore/x", "settings": map[string]any{"nope": 1}},
	} {
		if msg := s.CallErr(t, "datastore_create", args); !strings.Contains(msg, says) {
			t.Errorf("%v = %q, want it to say %q", args, msg, says)
		}
	}
	if n := len(srv.Requests("POST /config/datastore")); n != 1 {
		t.Errorf("a refusal still sent: %d sent", n)
	}
}

// A task that fails is the tool's failure, in the server's words.
func TestADatastoreThatFailsSaysWhy(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	srv.Answer("GET /nodes/localhost/tasks/"+storeUPID+"/status", `{"upid":"`+storeJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"endtime":1797980770,"type":"create-datastore","id":"lab","user":"admin@pbs!mcp","status":"stopped","exitstatus":"unable to create chunk store 'lab' - mkdir failed: No space left on device"}`)
	s := session(t, srv, everything)

	if msg := s.CallErr(t, "datastore_create", map[string]any{"datastore": "lab", "path": "/datastore/lab"}); !strings.Contains(msg, "making the datastore lab failed: unable to create chunk store") || !strings.Contains(msg, "No space left") {
		t.Errorf("a failed task = %q", msg)
	}
}

// A removal names the jobs that go with a datastore, and its backups only when they go too; the server is told which.
func TestADatastoreRemovalSaysWhatGoes(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	s := session(t, srv, everything)

	kept := s.Call(t, "datastore_delete", map[string]any{"datastore": "backups"})
	want := "the datastore backups and its settings|the verify job verify-all|the prune job prune-daily|the sync job copy-local"
	if got := strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), "|"); got != want || !strings.Contains(acctest.Str(kept["note"]), "stay in /datastore/backups") {
		t.Errorf("without confirm = %q, %v", got, kept["note"])
	}
	all := s.Call(t, "datastore_delete", map[string]any{"datastore": "backups", "destroy_data": true, "keep_jobs": true})
	if got := acctest.Strs(t, all["would_go"], "would_go"); len(got) != 2 || !strings.Contains(got[1], "3 backups of 1 guests") {
		t.Errorf("with destroy_data and keep_jobs = %v", got)
	}
	if n := len(srv.Requests("DELETE /config/datastore/backups")); n != 0 {
		t.Fatalf("removed without confirm: %d sent", n)
	}

	gone := s.Call(t, "datastore_delete", map[string]any{"datastore": "backups", "destroy_data": true, "confirm": true})
	q := srv.Last("DELETE /config/datastore/backups").Query
	if !acctest.BoolOf(gone["removed"]) || q.Get("destroy-data") != "true" || q.Get("keep-job-configs") != "false" {
		t.Errorf("with confirm = %v, sent %v", gone, q)
	}
}

// A namespace is made only in one that is there, and removed with backups only when asked to take them too.
func TestANamespaceIsMadeAndRemoved(t *testing.T) {
	t.Parallel()

	srv := withStores(t)
	s := session(t, srv, everything)

	s.Call(t, "namespace_create", map[string]any{"datastore": "backups", "namespace": "/pve/b/"})
	if body := sentBody(t, srv, "POST /admin/datastore/backups/namespace"); body["name"] != "b" || body["parent"] != "pve" {
		t.Errorf("sent %v", body)
	}
	for says, ns := range map[string]string{"already": "pve/a", "no namespace pve/x to make y in": "pve/x/y"} {
		if msg := s.CallErr(t, "namespace_create", map[string]any{"datastore": "backups", "namespace": ns}); !strings.Contains(msg, says) {
			t.Errorf("%s = %q, want it to say %q", ns, msg, says)
		}
	}

	if msg := s.CallErr(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve", "confirm": true}); !strings.Contains(msg, "2 backups") || !strings.Contains(msg, "delete_backups") {
		t.Errorf("one with backups = %q", msg)
	}
	kept := s.Call(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve", "delete_backups": true})
	if got := strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), "|"); got != "the namespace pve|the namespace pve/a|2 backups in it and under it, for good" {
		t.Errorf("without confirm = %q", got)
	}
	gone := s.Call(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "pve", "delete_backups": true, "confirm": true})
	q := srv.Last("DELETE /admin/datastore/backups/namespace").Query
	if acctest.NumOr0(gone["removed_backups"]) != 2 || q.Get("ns") != "pve" || q.Get("delete-groups") != "true" {
		t.Errorf("with confirm = %v, sent %v", gone, q)
	}
	if msg := s.CallErr(t, "namespace_delete", map[string]any{"datastore": "backups", "namespace": "gone"}); !strings.Contains(msg, "it has pve, pve/a") {
		t.Errorf("one there is not = %q", msg)
	}
}
