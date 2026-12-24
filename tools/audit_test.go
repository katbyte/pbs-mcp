package tools

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// aDayAfter is a day after the newest thing the stand-in holds, so the audits are held to one clock.
var aDayAfter = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

// checks is what an audit found, as severity check@name, sorted.
func checks(t *testing.T, f *findings, err error) []string {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(f.all))
	for _, finding := range f.all {
		out = append(out, finding.Severity+" "+finding.Check+"@"+finding.Name)
	}
	slices.Sort(out)

	return out
}

// withDatastores is a server that lists the datastores and their space, and the server's own disk.
func withDatastores(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := withJobs(t)
	srv.Answer("GET /admin/datastore", datastoresAnswer)
	srv.Answer("GET /status/datastore-usage", usageAnswer)
	srv.Answer("GET /nodes/localhost/status", nodeStatus)

	return srv
}

// audit_space finds a datastore nearly full and the ones in maintenance; an offline one is not also unreadable, and one not filling is not filling.
func TestAuditSpaceFindsWhatCannotTakeTheNextBackup(t *testing.T) {
	t.Parallel()

	r := &registry{pbs: withDatastores(t).Client()}
	f, err := spaceAudit{fullPercent: defaultFullPercent, fullDays: defaultFullDays, now: aDayAfter}.run(t.Context(), r)
	got := checks(t, f, err)
	want := []string{"critical datastore_full@backups", "warning datastore_in_maintenance@parked", "warning datastore_in_maintenance@spare"}
	if !slices.Equal(got, want) {
		t.Errorf("audit_space found %v, want %v", got, want)
	}

	// filling up is held to the days given, and fullness to the per cent given
	f, err = spaceAudit{fullPercent: 10, fullDays: 365 * 100, now: aDayAfter}.run(t.Context(), r)
	got = checks(t, f, err)
	for _, want := range []string{"warning datastore_filling@backups", "warning datastore_full@archive", "warning datastore_full@spare", "warning server_disk_full@localhost"} {
		if !slices.Contains(got, want) {
			t.Errorf("with low limits audit_space found %v, want %s among them", got, want)
		}
	}
}

// audit_jobs finds the jobs that failed and the datastores nothing checks or prunes, and leaves one offline alone.
func TestAuditJobsFindsWhatIsNotGettingDone(t *testing.T) {
	t.Parallel()

	r := &registry{pbs: withDatastores(t).Client()}
	f, err := jobAudit{}.run(t.Context(), r)
	got := checks(t, f, err)
	want := []string{
		"critical verify_failed@verify-all",
		"notice datastore_unpruned@archive",
		"notice datastore_unpruned@spare",
		"notice gc_failed@backups",
		"notice prune_off@prune-archive",
		"notice verify_unscheduled@verify-lab",
		"warning datastore_unverified@archive",
		"warning datastore_unverified@spare",
		"warning gc_unscheduled@spare",
		"warning sync_failed@copy-offsite",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit_jobs found\n%v\nwant\n%v", got, want)
	}
}

// audit_backups looks in every namespace of every datastore it can read: a damaged backup is a warning, a damaged newest one critical, and a group
// whose newest is old has stopped.
func TestAuditBackupsFindsWhatWouldLetARestoreDown(t *testing.T) {
	t.Parallel()

	srv := withDatastores(t)
	srv.Answer("GET /admin/datastore/backups/namespace", `[{"ns":""},{"ns":"lab"}]`)
	srv.Answer("GET /admin/datastore/backups/snapshots", "[]")
	srv.AnswerWhen("GET /admin/datastore/backups/snapshots", "ns", "lab", snapshotsAnswer)
	srv.Answer("GET /admin/datastore/archive/namespace", `[{"ns":""}]`)
	srv.Answer("GET /admin/datastore/archive/snapshots", `[{"backup-type":"vm","backup-id":"300","backup-time":1797000000,"protected":false,"size":1,"files":[]}]`)
	srv.Answer("GET /admin/datastore/spare/namespace", `[{"ns":""}]`)
	srv.Answer("GET /admin/datastore/spare/snapshots", `[{"backup-type":"host","backup-id":"fileserver","backup-time":1797900000,"protected":false,"size":1,"verification":{"state":"failed","upid":"`+verifyJSON+`"},"files":[]}]`)
	r := &registry{pbs: srv.Client()}

	f, err := backupAudit{staleDays: defaultStaleDays, now: aDayAfter}.run(t.Context(), r)
	got := checks(t, f, err)
	want := []string{"critical newest_backup_damaged@host/fileserver", "warning backup_damaged@vm/100", "warning backup_stale@vm/300"}
	if !slices.Equal(got, want) {
		t.Errorf("audit_backups found %v, want %v", got, want)
	}
	if f.checked != 4 {
		t.Errorf("audit_backups checked %d groups, want 4", f.checked)
	}
	for _, finding := range f.all {
		if finding.Check == "backup_damaged" && (finding.Namespace != "lab" || finding.Datastore != "backups") {
			t.Errorf("the damaged backup is placed at %+v", finding)
		}
	}
	if slices.Contains(srv.Calls(), "GET /admin/datastore/parked/namespace") {
		t.Error("a datastore offline for maintenance was asked for its backups")
	}
}

// audit_tasks finds the backups whose last try failed, not the ones a later try put right, leaves the jobs' runs to audit_jobs, and notes a task
// running for over a day.
func TestAuditTasksFindsTheLastTryThatFailed(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	// vm/100 failed before it worked, so only vm/102, whose last try failed, is a finding
	srv.Answer("GET /nodes/localhost/tasks", strings.TrimSuffix(tasksAnswer, "]")+`,{"upid":"`+backupJSON+`","node":"localhost","pid":1,"pstart":218700025,"starttime":1797000000,"endtime":1797000010,"status":"connection error: not connected","worker_type":"backup","worker_id":"backups:vm/100","user":"writer@pbs!backup"}]`)
	r := &registry{pbs: srv.Client()}

	f, err := taskAudit{days: defaultTaskAuditDays, now: aDayAfter}.run(t.Context(), r)
	got := checks(t, f, err)
	want := []string{"critical backup_failed@" + failedUPID, "notice task_long_running@" + verifyUPID}
	if !slices.Equal(got, want) {
		t.Errorf("audit_tasks found %v, want %v", got, want)
	}
	if f.checked != 2 {
		t.Errorf("audit_tasks checked %d things done, want 2: the two backups", f.checked)
	}
	if q := srv.Last("GET /nodes/localhost/tasks").Query; q.Get("since") != "1797465600" {
		t.Errorf("the tasks were asked for with %v, want since 7 days before", q)
	}
}

// audit_all runs every audit and counts what each found; each finding names the audit that found it.
func TestAuditAllCountsEveryAudit(t *testing.T) {
	t.Parallel()

	srv := withDatastores(t)
	for _, store := range []string{"backups", "archive", "spare"} {
		srv.Answer("GET /admin/datastore/"+store+"/namespace", `[{"ns":""}]`)
		srv.Answer("GET /admin/datastore/"+store+"/snapshots", "[]")
	}
	srv.Answer("GET /nodes/localhost/tasks", "[]")
	out := session(t, srv, Options{}).Call(t, "audit_all", map[string]any{"limit": 2})

	counted := acctest.Rows(t, out["audits"], "audits")
	audits := make([]string, 0, len(counted))
	total := 0
	for _, row := range counted {
		audits = append(audits, acctest.Str(row["audit"]))
		total += acctest.Num(t, row["critical"], "critical") + acctest.Num(t, row["warning"], "warning") + acctest.Num(t, row["notice"], "notice")
	}
	if !slices.Equal(audits, []string{"audit_space", "audit_jobs", "audit_backups", "audit_tasks"}) {
		t.Errorf("audits = %v", audits)
	}
	if total != acctest.Num(t, out["total"], "total") || total != acctest.Num(t, out["critical"], "critical")+acctest.Num(t, out["warning"], "warning")+acctest.Num(t, out["notice"], "notice") {
		t.Errorf("the counts do not add up: %v", out)
	}
	rows := acctest.Rows(t, out["findings"], "findings")
	if len(rows) != 2 || rows[0]["severity"] != critical || rows[0]["audit"] == nil {
		t.Errorf("the first page = %v, want the gravest two, each naming its audit", rows)
	}
	if byCheck := acctest.Object(t, out["by_check"], "by_check"); !slices.Contains(slices.Collect(maps.Keys(byCheck)), "verify_failed") {
		t.Errorf("by_check = %v", byCheck)
	}
}

// Each audit takes its own limits, and leaves them at the usual when not given.
func TestEachAuditTakesItsOwnLimits(t *testing.T) {
	t.Parallel()

	srv := withDatastores(t)
	srv.Answer("GET /nodes/localhost/tasks", "[]")
	s := session(t, srv, Options{})

	tight := s.Call(t, "audit_space", map[string]any{"full_percent": 10})
	usual := s.Call(t, "audit_space", nil)
	if acctest.Num(t, tight["total"], "total") <= acctest.Num(t, usual["total"], "total") {
		t.Errorf("a lower full_percent found no more: %v against %v", tight, usual)
	}
	for _, store := range []string{"backups", "archive", "spare"} {
		srv.Answer("GET /admin/datastore/"+store+"/namespace", `[{"ns":""}]`)
		srv.Answer("GET /admin/datastore/"+store+"/snapshots", `[{"backup-type":"vm","backup-id":"300","backup-time":1797000000,"protected":false,"size":1,"files":[]}]`)
	}
	if stale := s.Call(t, "audit_backups", map[string]any{"stale_days": 100000}); acctest.Num(t, stale["total"], "total") != 0 || acctest.Num(t, stale["checked"], "checked") != 3 {
		t.Errorf("with a backup taken in 2026 not stale until 100000 days on, audit_backups = %v", stale)
	}
	s.Call(t, "audit_tasks", map[string]any{"days": 1})
	if q := srv.Last("GET /nodes/localhost/tasks").Query; q.Get("since") == "" {
		t.Errorf("audit_tasks asked for %v", q)
	}
	if out := s.Call(t, "audit_jobs", nil); acctest.Num(t, out["checked"], "checked") == 0 {
		t.Errorf("audit_jobs checked nothing: %v", out)
	}
}
