package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// rowsOf is a list tool's rows, by the name it answers them under.
func rowsOf(t *testing.T, out map[string]any, field string) map[string]map[string]any {
	t.Helper()

	rows := map[string]map[string]any{}
	for _, row := range acctest.Rows(t, out[field], field) {
		rows[acctest.Str(row["id"])+acctest.Str(row["datastore"])] = row
	}

	return rows
}

// The garbage collections say how much a datastore's backups share and what waits to be freed; one never run says nothing of it.
func TestGCJobListSaysWhatEachRunFreed(t *testing.T) {
	t.Parallel()

	s := session(t, withJobs(t), Options{})
	rows := rowsOf(t, s.Call(t, "gc_job_list", nil), "garbage_collections")

	backups := rows["backups"]
	if backups["deduplication"] != "10.0" || acctest.Num(t, backups["pending_bytes"], "pending_bytes") != 2048 || backups["last_run_status"] != "WARNINGS: 2" || acctest.BoolOf(backups["last_run_ok"]) || backups["schedule"] != "daily" || backups["last_run_ended"] != "2026-12-22T22:44:40Z" {
		t.Errorf("backups = %v", backups)
	}
	if spare := rows["spare"]; spare["last_run_status"] != nil || spare["deduplication"] != nil || spare["schedule"] != nil {
		t.Errorf("a datastore never collected = %v", spare)
	}

	if one := acctest.Rows(t, s.Call(t, "gc_job_list", map[string]any{"datastore": "spare"})["garbage_collections"], "garbage_collections"); len(one) != 1 {
		t.Errorf("one datastore's = %v", one)
	}
}

// A job's max_depth is left out when it reaches every namespace under its own, and is 0 when it reaches none: the two are told apart.
func TestVerifyJobListTellsNoDepthFromAll(t *testing.T) {
	t.Parallel()

	rows := rowsOf(t, session(t, withJobs(t), Options{}).Call(t, "verify_job_list", nil), "verify_jobs")

	lab, all := rows["verify-labbackups"], rows["verify-allbackups"]
	if lab["max_depth"] == nil || acctest.Num(t, lab["max_depth"], "max_depth") != 0 || lab["namespace"] != "lab" || !acctest.BoolOf(lab["last_run_ok"]) {
		t.Errorf("verify-lab = %v", lab)
	}
	if all["max_depth"] != nil || !acctest.BoolOf(all["skip_verified"]) || acctest.Num(t, all["outdated_after_days"], "outdated_after_days") != 30 || acctest.BoolOf(all["last_run_ok"]) || all["next_run"] != "2099-01-01T03:00:00Z" {
		t.Errorf("verify-all = %v", all)
	}
}

// A prune job says what it keeps; a sync job made with no direction pulls, and says where it copies from.
func TestPruneAndSyncJobListsSayWhatEachDoes(t *testing.T) {
	t.Parallel()

	srv := withJobs(t)
	s := session(t, srv, Options{Toolsets: []string{"jobs"}})
	prunes := rowsOf(t, s.Call(t, "prune_job_list", nil), "prune_jobs")
	if daily := prunes["prune-dailybackups"]; acctest.Num(t, acctest.Object(t, daily["keep"], "keep")["daily"], "daily") != 7 || acctest.Num(t, daily["max_depth"], "max_depth") != 1 || daily["disabled"] != nil {
		t.Errorf("prune-daily = %v", daily)
	}
	if archive := prunes["prune-archivearchive"]; !acctest.BoolOf(archive["disabled"]) {
		t.Errorf("prune-archive = %v", archive)
	}

	syncs := rowsOf(t, s.Call(t, "sync_job_list", nil), "sync_jobs")
	if local := syncs["copy-to-archivearchive"]; local["direction"] != "pull" || local["remote"] != nil || local["remote_store"] != "backups" || len(acctest.Strs(t, local["group_filter"], "group_filter")) != 1 {
		t.Errorf("copy-to-archive = %v", local)
	}
	if offsite := syncs["copy-offsitearchive"]; offsite["remote"] != "offsite" || !acctest.BoolOf(offsite["remove_vanished"]) || offsite["last_run_status"] != "client error (Connect)" {
		t.Errorf("copy-offsite = %v", offsite)
	}

	if got := srv.Last("GET /admin/sync").Query.Get("sync-direction"); got != "all" {
		t.Errorf("the sync jobs were asked for in the direction %q, want all, as the server lists only pulls unless told", got)
	}

	remotes := acctest.Rows(t, s.Call(t, "remote_list", nil)["remotes"], "remotes")
	if len(remotes) != 1 || remotes[0]["host"] != "offsite.example.net" || remotes[0]["auth_id"] != "sync@pbs" || acctest.Num(t, remotes[0]["port"], "port") != 8007 {
		t.Errorf("remotes = %v", remotes)
	}
}

// Running a job says what it would do on a dry run and starts nothing, starts it otherwise and answers its task, and refuses one that is not there
// or is running already.
func TestJobsRunOnlyWhenAskedAndOnlyOnce(t *testing.T) {
	t.Parallel()

	srv := withJobs(t)
	srv.Answer("POST /admin/verify/verify-all/run", `"`+verifyJSON+`"`)
	srv.Answer("POST /admin/prune/prune-daily/run", `"`+backupJSON+`"`)
	srv.Answer("POST /admin/sync/copy-offsite/run", `"`+backupJSON+`"`)
	srv.Answer("POST /admin/datastore/backups/gc", `"`+gcJSON+`"`)
	s := session(t, srv, everything)

	dry := s.Call(t, "prune_job_run", map[string]any{"id": "prune-daily", "dry_run": true})
	if changes := strings.Join(acctest.Strs(t, dry["changes"], "changes"), ""); !strings.Contains(changes, "would start the prune job prune-daily, which removes the backups in backups, namespace lab and the namespaces just under it that it does not keep: it keeps last 3, daily 7") || dry["task"] != nil {
		t.Errorf("a dry run = %v", dry)
	}
	if len(srv.Requests("POST /admin/prune/prune-daily/run")) != 0 {
		t.Error("a dry run ran the job")
	}

	for tool, args := range map[string]map[string]any{"verify_job_run": {"id": "verify-all"}, "prune_job_run": {"id": "prune-daily"}, "sync_job_run": {"id": "copy-offsite"}, "gc_run": {"datastore": "backups"}} {
		out := s.Call(t, tool, args)
		task := acctest.Object(t, out["task"], "task")
		if !strings.HasPrefix(acctest.Str(task["upid"]), "UPID:pbs-test:") || task["status"] != "running" || task["node"] != "pbs-test" || task["started"] == nil || !strings.Contains(acctest.Str(out["note"]), "task_get") {
			t.Errorf("%s = %v", tool, out)
		}
	}
	if note := acctest.Str(s.Call(t, "sync_job_run", map[string]any{"id": "copy-offsite", "dry_run": true})["note"]); !strings.Contains(note, "it also removes from archive the backups gone from backups on offsite") {
		t.Errorf("a sync that removes what vanished says = %q", note)
	}

	if msg := s.CallErr(t, "verify_job_run", map[string]any{"id": "verify-nope"}); !strings.Contains(msg, `there is no verify job "verify-nope": there are verify-all, verify-lab`) {
		t.Errorf("a job that is not there = %q", msg)
	}
	if msg := s.CallErr(t, "gc_run", map[string]any{"datastore": "gone"}); !strings.Contains(msg, "there is no datastore") {
		t.Errorf("a datastore that is not there = %q", msg)
	}

	srv.Answer("GET /admin/verify", `[{"id":"verify-lab","last-run-upid":"`+verifyJSON+`","ns":"lab","store":"backups"}]`)
	if msg := s.CallErr(t, "verify_job_run", map[string]any{"id": "verify-lab"}); !strings.Contains(msg, "is running now") {
		t.Errorf("a job running already = %q", msg)
	}
}
