//go:build acceptance

package tools_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/tools"
)

// server_info names the server by its certificate, as a client is told to trust it, and says what the token may do.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestServerInfoSaysWhatTheServerIs(t *testing.T) {
	live(t)

	out := suite.Call(t, "server_info", nil)
	if !strings.HasPrefix(acctest.Str(out["version"]), "4.2.") || !strings.EqualFold(acctest.Str(out["fingerprint"]), world.Fingerprint) || out["subscription"] != "notfound" {
		t.Errorf("server_info = %v", out)
	}
	if acctest.Num(t, out["cpus"], "cpus") == 0 || acctest.Decimal(t, out["memory_bytes"], "memory_bytes") == 0 || acctest.Num(t, out["uptime_seconds"], "uptime_seconds") == 0 {
		t.Errorf("the hardware reads as %v", out)
	}
	if privs := acctest.Object(t, out["privileges"], "privileges"); !slices.Contains(acctest.Strs(t, privs["/"], "/"), "Datastore.Modify") || out["note"] != nil {
		t.Errorf("the admin token's privileges = %v, note %v", privs, out["note"])
	}

	// the token that may only look is told so when it is given the tools that change something
	note := acctest.Str(asReader(t, tools.Options{EnableWrite: true}).Call(t, "server_info", nil)["note"])
	if !strings.Contains(note, "the token may only look") {
		t.Errorf("the reader's note = %q", note)
	}
}

// datastore_list joins each datastore with its space, and says which are in maintenance and why.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestDatastoreListSaysWhichCanBeUsed(t *testing.T) {
	live(t)

	stores := rows(t, suite, "datastore_list", nil, "datastores", "name")
	if names := slices.Sorted(maps.Keys(stores)); !slices.Equal(names, []string{testenv.Archive, testenv.Backups, testenv.Parked, testenv.Spare}) {
		t.Fatalf("datastores = %v", names)
	}
	if b := stores[testenv.Backups]; acctest.Decimal(t, b["total_bytes"], "total_bytes") == 0 || acctest.Decimal(t, b["used_bytes"], "used_bytes") == 0 || b["maintenance"] != nil || b["error"] != nil {
		t.Errorf("backups = %v", b)
	}
	if s := stores[testenv.Spare]; s["maintenance"] != "read-only" || s["maintenance_message"] != "moving disks" {
		t.Errorf("spare = %v", s)
	}
	if p := stores[testenv.Parked]; p["maintenance"] != "offline" || !strings.Contains(acctest.Str(p["error"]), "offline") {
		t.Errorf("parked = %v", p)
	}
}

// The backups are found where they are: groups in a datastore and its namespace, and each backup with what its verify found.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestBackupsAreListedWhereTheyAre(t *testing.T) {
	live(t)

	if spaces := rows(t, suite, "namespace_list", map[string]any{"datastore": testenv.Backups}, "namespaces", "namespace"); len(spaces) != 1 || spaces[testenv.Lab] == nil {
		t.Errorf("namespaces = %v", spaces)
	}

	groups := map[string]map[string]any{}
	for _, g := range acctest.Rows(t, suite.Call(t, "backup_group_list", map[string]any{"datastore": testenv.Backups, "limit": 1000})["groups"], "groups") {
		groups[acctest.Str(g["backup_type"])+"/"+acctest.Str(g["backup_id"])] = g
	}
	for _, want := range []string{"ct/200", "host/laptop", "vm/100", "vm/101"} {
		if groups[want] == nil {
			t.Errorf("the group %s is missing: %v", want, groups)
		}
	}
	if vm := groups["vm/100"]; acctest.Num(t, vm["backups"], "backups") != 3 || vm["owner"] != testenv.Writer {
		t.Errorf("vm/100 = %v", vm)
	}
	lab := acctest.Rows(t, suite.Call(t, "backup_group_list", map[string]any{"datastore": testenv.Backups, "namespace": testenv.Lab})["groups"], "groups")
	if len(lab) != 1 || lab[0]["namespace"] != testenv.Lab || lab[0]["backup_id"] != "100" {
		t.Errorf("the lab's groups = %v", lab)
	}

	// vm/101's newest backup was damaged after it was taken, and the verify found it; the one before is good
	vm101 := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Backups, "backup_type": "vm", "backup_id": "101"})["backups"], "backups")
	if len(vm101) != 2 || vm101[0]["verified"] != "failed" || vm101[1]["verified"] != "ok" || acctest.Str(vm101[0]["backup_time"]) <= acctest.Str(vm101[1]["backup_time"]) {
		t.Errorf("vm/101's backups = %v", vm101)
	}
	vm100 := acctest.Rows(t, suite.Call(t, "backup_snapshot_list", map[string]any{"datastore": testenv.Backups, "backup_type": "vm", "backup_id": "100"})["backups"], "backups")
	if len(vm100) != 3 || !acctest.BoolOf(vm100[2]["protected"]) || vm100[0]["verified"] != nil || acctest.BoolOf(vm100[0]["encrypted"]) {
		t.Errorf("vm/100's backups, newest first = %v", vm100)
	}

	if msg := suite.CallErr(t, "backup_snapshot_list", map[string]any{"datastore": "gone"}); !strings.Contains(msg, "no such datastore") {
		t.Errorf("a datastore that is not there = %q", msg)
	}
}

// A backup cut off partway is a failed task, and task_get and task_log say why.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestTasksSayWhatFailedAndWhy(t *testing.T) {
	live(t)

	failed := acctest.Rows(t, suite.Call(t, "task_list", map[string]any{"type": "backup", "failed": true, "since": "2000-01-01T00:00:00Z", "limit": 1000})["tasks"], "tasks")
	var upid string
	for _, task := range failed {
		if task["worker_id"] == testenv.Backups+":vm/102" {
			upid = acctest.Str(task["upid"])
		}
		if acctest.BoolOf(task["ok"]) || task["type"] != "backup" {
			t.Errorf("a task listed as failed = %v", task)
		}
	}
	if upid == "" {
		t.Fatalf("the cut-off backup of vm/102 is not among the failed backups: %v", failed)
	}

	got := calm(t, "task_get", map[string]any{"upid": upid})
	if acctest.BoolOf(got["ok"]) || got["datastore"] != testenv.Backups || got["backup_id"] != "102" || acctest.Num(t, got["log_lines"], "log_lines") == 0 || len(acctest.Strs(t, got["last_lines"], "last_lines")) == 0 {
		t.Errorf("task_get = %v", got)
	}

	first := suite.Call(t, "task_log", map[string]any{"upid": upid, "limit": 1})
	second := suite.Call(t, "task_log", map[string]any{"upid": upid, "offset": 1, "limit": 1})
	if lines := acctest.Strs(t, first["lines"], "lines"); len(lines) != 1 || acctest.Num(t, first["total"], "total") != acctest.Num(t, got["log_lines"], "log_lines") || acctest.Num(t, first["next_offset"], "next_offset") != 1 {
		t.Errorf("the first line = %v", first)
	}
	if a, b := acctest.Strs(t, first["lines"], "lines"), acctest.Strs(t, second["lines"], "lines"); len(b) != 1 || a[0] == b[0] {
		t.Errorf("the second line = %v after %v", b, a)
	}
}

// The jobs say how their last runs went: the verify that finds the damage failed, the copy from the server that is not there failed, and the rest
// worked.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestJobsSayHowTheirLastRunWent(t *testing.T) {
	live(t)

	gcs := rows(t, suite, "gc_job_list", nil, "garbage_collections", "datastore")
	if b := gcs[testenv.Backups]; !strings.HasPrefix(acctest.Str(b["last_run_status"]), "WARNINGS") || acctest.Decimal(t, b["disk_bytes"], "disk_bytes") == 0 || b["deduplication"] == nil {
		t.Errorf("the garbage collection of backups = %v", b)
	}

	verifies := rows(t, suite, "verify_job_list", nil, "verify_jobs", "id")
	if all := verifies[testenv.VerifyAll]; acctest.BoolOf(all["last_run_ok"]) || all["max_depth"] != nil || all["schedule"] == nil {
		t.Errorf("verify-all = %v", all)
	}
	if lab := verifies[testenv.VerifyLab]; !acctest.BoolOf(lab["last_run_ok"]) || lab["namespace"] != testenv.Lab || lab["max_depth"] == nil || acctest.Num(t, lab["max_depth"], "max_depth") != 0 {
		t.Errorf("verify-lab = %v", lab)
	}

	prunes := rows(t, suite, "prune_job_list", nil, "prune_jobs", "id")
	if daily := prunes[testenv.PruneDaily]; acctest.Num(t, acctest.Object(t, daily["keep"], "keep")["last"], "last") != 3 || daily["disabled"] != nil {
		t.Errorf("prune-daily = %v", daily)
	}
	if archive := prunes[testenv.PruneArchive]; !acctest.BoolOf(archive["disabled"]) {
		t.Errorf("prune-archive = %v", archive)
	}

	// the token that may only look sees the copy from another server, as it may see the other servers
	for _, s := range []*acctest.Suite{suite, asReader(t, tools.Options{})} {
		syncs := rows(t, s, "sync_job_list", nil, "sync_jobs", "id")
		if local := syncs[testenv.CopyToArchive]; local["direction"] != "pull" || local["remote"] != nil || local["datastore"] != testenv.Archive || !acctest.BoolOf(local["last_run_ok"]) {
			t.Errorf("copy-to-archive = %v", local)
		}
		if offsite := syncs[testenv.CopyOffsite]; offsite["remote"] != testenv.Offsite || acctest.BoolOf(offsite["last_run_ok"]) {
			t.Errorf("copy-offsite = %v", offsite)
		}
	}

	if remotes := rows(t, suite, "remote_list", nil, "remotes", "name"); remotes[testenv.Offsite]["auth_id"] != "sync@pbs" || acctest.Num(t, remotes[testenv.Offsite]["port"], "port") != 1 {
		t.Errorf("remotes = %v", remotes)
	}
}
