package tools

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// task_list asks for every task in the window at once, and names each by its host and what it was about: the list says localhost, and the task's
// ID the host's name.
func TestTaskListNamesEachTaskAndWhatItWasAbout(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /nodes/localhost/tasks", tasksAnswer)
	out := session(t, srv, Options{}).Call(t, "task_list", nil)
	rows := acctest.Rows(t, out["tasks"], "tasks")
	if len(rows) != 3 || acctest.Num(t, out["total"], "total") != 3 {
		t.Fatalf("tasks = %v", out)
	}

	running, failed, ok := rows[0], rows[1], rows[2]
	if running["status"] != "running" || acctest.BoolOf(running["ok"]) || running["ended"] != nil || running["datastore"] != "backups" || running["node"] != "pbs-test" || running["upid"] != verifyUPID {
		t.Errorf("the running verify = %v", running)
	}
	if failed["status"] != "connection error: not connected" || acctest.BoolOf(failed["ok"]) || failed["backup_type"] != "vm" || failed["backup_id"] != "102" || failed["started"] != "2026-12-22T00:40:00Z" {
		t.Errorf("the failed backup = %v", failed)
	}
	if !acctest.BoolOf(ok["ok"]) || ok["ended"] != "2026-12-19T22:44:10Z" || ok["user"] != "writer@pbs!backup" || ok["worker_id"] != "backups:vm/100" {
		t.Errorf("the backup that worked = %v", ok)
	}

	// the server's count is not one, so every task in the window is asked for at once; the window is the last 7 days
	q := srv.Last("GET /nodes/localhost/tasks").Query
	since, _ := strconv.Atoi(q.Get("since"))
	if q.Get("limit") != "0" || time.Since(time.Unix(int64(since), 0)).Round(time.Hour) != 7*24*time.Hour {
		t.Errorf("the tasks were asked for with %v", q)
	}
}

// What a list is narrowed to is what the server is asked for, and a time is taken as an answer gives one.
func TestTaskListAsksTheServerForWhatItIsNarrowedTo(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /nodes/localhost/tasks", "[]")
	s := session(t, srv, Options{})
	s.Call(t, "task_list", map[string]any{"type": "backup", "datastore": "backups", "failed": true, "running": true, "user": "writer@pbs!backup", "since": "2026-12-19T22:44:02Z", "until": "1797984000"})

	q := srv.Last("GET /nodes/localhost/tasks").Query
	for name, want := range map[string]string{"typefilter": "backup", "store": "backups", "errors": "true", "running": "true", "userfilter": "writer@pbs!backup", "since": "1797720242", "until": "1797984000"} {
		if q.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, q.Get(name), want)
		}
	}

	// the server's kind holds the one asked for; only the kind itself is listed
	srv.Answer("GET /nodes/localhost/tasks", `[{"upid":"`+backupJSON+`","node":"localhost","pid":1,"pstart":218700025,"starttime":1797000000,"worker_type":"backup","worker_id":"backups:vm/100","user":"writer@pbs!backup"},{"upid":"`+tapeUPID+`","node":"localhost","pid":1,"pstart":218700025,"starttime":1797000001,"worker_type":"tape-backup","worker_id":"backups:pool-lab:vtape","user":"admin@pbs!mcp"}]`)
	if got := acctest.Rows(t, s.Call(t, "task_list", map[string]any{"type": "backup"})["tasks"], "tasks"); len(got) != 1 || got[0]["type"] != "backup" {
		t.Errorf("the backups = %v", got)
	}

	if msg := s.CallErr(t, "task_list", map[string]any{"since": "last week"}); !strings.Contains(msg, "is not a time") {
		t.Errorf("a since that is not a time = %q", msg)
	}
}

// log is a task log's page as the server answers it: its lines from first, numbered from 1, and how many there are beside them.
func log(first, count, total int) string {
	lines := make([]string, 0, count)
	for n := first; n < first+count; n++ {
		lines = append(lines, fmt.Sprintf(`{"n":%d,"t":"line %d"}`, n, n))
	}

	return fmt.Sprintf(`{"data":[%s],"total":%d}`, strings.Join(lines, ","), total)
}

// task_get says where a task stands and gives the last lines of its log, read from where they start once the log is known to be longer.
func TestTaskGetGivesTheLastLinesOfTheLog(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	status := "/nodes/localhost/tasks/" + failedUPID + "/status"
	srv.Answer("GET "+status, `{"upid":"`+failedJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797900000,"type":"backup","id":"backups:vm/102","user":"writer@pbs!backup","status":"stopped","exitstatus":"connection error: not connected"}`)
	logPath := "GET /nodes/localhost/tasks/" + failedUPID + "/log"
	srv.AnswerWholeWhen(logPath, "start", "1", log(1, 20, 25))
	srv.AnswerWholeWhen(logPath, "start", "6", log(6, 20, 25))
	out := session(t, srv, Options{}).Call(t, "task_get", map[string]any{"upid": failedUPID})

	if out["status"] != "connection error: not connected" || acctest.BoolOf(out["ok"]) || out["backup_id"] != "102" || acctest.Num(t, out["log_lines"], "log_lines") != 25 {
		t.Errorf("task_get = %v", out)
	}
	if lines := acctest.Strs(t, out["last_lines"], "last_lines"); len(lines) != 20 || lines[0] != "line 6" || lines[19] != "line 25" {
		t.Errorf("the last lines = %v", lines)
	}
}

// A running task's status says so, though the server has no exit status for it yet; a short log is read once.
func TestTaskGetSaysARunningTaskIsRunning(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /nodes/localhost/tasks/"+verifyUPID+"/status", `{"upid":"`+verifyJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"type":"verificationjob","id":"backups:verify-lab","user":"admin@pbs!mcp","status":"running"}`)
	srv.AnswerWhole("GET /nodes/localhost/tasks/"+verifyUPID+"/log", log(1, 2, 2))
	out := session(t, srv, Options{}).Call(t, "task_get", map[string]any{"upid": verifyUPID})

	if out["status"] != "running" || out["ended"] != nil || len(acctest.Strs(t, out["last_lines"], "last_lines")) != 2 {
		t.Errorf("a running task = %v", out)
	}
	if n := len(srv.Requests("GET /nodes/localhost/tasks/" + verifyUPID + "/log")); n != 1 {
		t.Errorf("a short log was read %d times", n)
	}
}

// task_log pages through a log from the first line: an offset of 10 is the server's line 11.
func TestTaskLogPagesFromTheFirstLine(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	logPath := "GET /nodes/localhost/tasks/" + backupUPID + "/log"
	srv.AnswerWhole(logPath, log(11, 5, 30))
	s := session(t, srv, Options{})
	out := s.Call(t, "task_log", map[string]any{"upid": backupUPID, "offset": 10, "limit": 5})

	if lines := acctest.Strs(t, out["lines"], "lines"); len(lines) != 5 || lines[0] != "line 11" {
		t.Errorf("lines = %v", lines)
	}
	if acctest.Num(t, out["total"], "total") != 30 || acctest.Num(t, out["next_offset"], "next_offset") != 15 {
		t.Errorf("the page = %v", out)
	}
	if q := srv.Last(logPath).Query; q.Get("start") != "11" || q.Get("limit") != "5" {
		t.Errorf("the log was asked for with %v", q)
	}

	if msg := s.CallErr(t, "task_log", map[string]any{"upid": "not-a-task"}); !strings.Contains(msg, "UPID") {
		t.Errorf("an ID that is not a task's = %q", msg)
	}
}

// task_stop stops a running task, and leaves one that has ended as it is; a dry run stops nothing.
func TestTaskStopStopsOnlyARunningTask(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /nodes/localhost/tasks/"+verifyUPID+"/status", `{"upid":"`+verifyJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797980765,"type":"verificationjob","id":"backups:verify-lab","user":"admin@pbs!mcp","status":"running"}`)
	srv.Answer("DELETE /nodes/localhost/tasks/"+verifyUPID, "null")
	srv.Answer("GET /nodes/localhost/tasks/"+backupUPID+"/status", `{"upid":"`+backupJSON+`","node":"pbs-test","pid":1,"pstart":218700025,"starttime":1797720242,"endtime":1797720250,"type":"backup","id":"backups:vm/100","user":"writer@pbs!backup","status":"stopped","exitstatus":"OK"}`)
	s := session(t, srv, everything)

	if out := s.Call(t, "task_stop", map[string]any{"upid": verifyUPID, "dry_run": true}); acctest.BoolOf(out["stopped"]) || len(srv.Requests("DELETE /nodes/localhost/tasks/"+verifyUPID)) != 0 {
		t.Errorf("a dry run = %v", out)
	}
	if out := s.Call(t, "task_stop", map[string]any{"upid": verifyUPID}); !acctest.BoolOf(out["stopped"]) || acctest.Object(t, out["task"], "task")["status"] != "running" || len(srv.Requests("DELETE /nodes/localhost/tasks/"+verifyUPID)) != 1 {
		t.Errorf("stopping a running task = %v", out)
	}
	if out := s.Call(t, "task_stop", map[string]any{"upid": backupUPID}); acctest.BoolOf(out["stopped"]) || acctest.Object(t, out["task"], "task")["status"] != "OK" || len(acctest.Strs(t, out["changes"], "changes")) != 0 || len(srv.Requests("DELETE /nodes/localhost/tasks/"+backupUPID)) != 0 {
		t.Errorf("stopping a task that ended = %v", out)
	}
}
