package tools

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// defaultTaskAuditDays is how far back audit_tasks looks unless told otherwise.
const defaultTaskAuditDays = 7

// longRun is how long a task may run before audit_tasks says so.
const longRun = 24 * time.Hour

// fromJobs are the kinds of task the jobs run, whose last run audit_jobs looks at.
var fromJobs = []string{"verificationjob", "prunejob", "syncjob", "garbage_collection"}

// taskAudit looks at the tasks that are not a job's, such as backups and restores, for the ones whose last try failed, and at any task that has run
// for a day.
type taskAudit struct {
	days int
	now  time.Time
}

func (a taskAudit) run(ctx context.Context, r *registry) (*findings, error) {
	all, err := r.tasks(ctx, taskIn{Since: when(a.now.AddDate(0, 0, -a.days))})
	if err != nil {
		return nil, err
	}

	f := &findings{}
	// the newest try of each thing done, and how many tries of it failed: a backup that failed and then worked is not a finding
	seen := map[string]bool{}
	failures := map[string]int{}
	for _, t := range all {
		if outcome(t.Status, critical) != "" {
			failures[t.Type+" "+t.WorkerID]++
		}
	}
	for _, t := range all {
		started, _ := time.Parse(time.RFC3339, t.Started)
		if t.Status == running && !started.IsZero() && a.now.Sub(started) > longRun {
			f.add(notice, "task_long_running", "task", t.UPID, t.Datastore, fmt.Sprintf("the %s task %s has been running since %s: task_log says whether it is moving", t.Type, orNothing(t.WorkerID, t.UPID), t.Started))
		}

		key := t.Type + " " + t.WorkerID
		if seen[key] || slices.Contains(fromJobs, t.Type) {
			continue
		}
		seen[key] = true
		f.checked++

		severity := outcome(t.Status, warning)
		if t.Type == "backup" && severity == warning && t.Status != "unknown" {
			severity = critical
		}
		if severity == "" {
			continue
		}
		detail := fmt.Sprintf("the last %s task of %s %s", t.Type, orNothing(t.WorkerID, "the server"), endedHow(t.Status))
		if n := failures[key]; n > 1 {
			detail += fmt.Sprintf(", one of %d that did not end OK in the last %d days", n, a.days)
		}
		f.add(severity, t.Type+"_failed", "task", t.UPID, t.Datastore, detail+"; task_log says why")
	}

	return f, nil
}

func registerTaskAudit(r *registry) {
	type auditTasksIn struct {
		Days int `json:"days,omitempty" jsonschema:"how far back to look, in days; 7 unless given"`
		auditIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_tasks",
		Description: "Find what the server was asked to do that did not get done, such as a backup or a restore whose last try failed or was lost, and tasks that have run for over a day. The jobs' own runs are audit_jobs'. A failure a later try put right is not a finding.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditTasksIn) (*mcp.CallToolResult, auditOut, error) {
		a := taskAudit{days: in.Days, now: time.Now()}
		if a.days <= 0 {
			a.days = defaultTaskAuditDays
		}

		f, err := a.run(ctx, r)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, f.answer(in.PageIn), nil
	})
}
