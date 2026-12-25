package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// task is one thing the server did or is doing, as pve-mcp gives one too: the same names, so a backup's task on one is matched with the other's.
type task struct {
	UPID       string `json:"upid"                  jsonschema:"the task's ID, which task_get and task_log take"`
	Node       string `json:"node"                  jsonschema:"the server that ran it, by its host name"`
	Type       string `json:"type"                  jsonschema:"what kind of task it is: backup, reader (a restore), garbage_collection, verificationjob, verify, prunejob, syncjob and so on"`
	WorkerID   string `json:"worker_id"             jsonschema:"what it was about, as the server writes it: a datastore, store:job, or store:vm/100 for a backup"`
	User       string `json:"user"                  jsonschema:"who started it: a user, or a token as user@realm!name"`
	Status     string `json:"status"                jsonschema:"running, or how it ended: OK, WARNINGS: n, unknown when the server lost track of it, or the error itself"`
	OK         bool   `json:"ok"                    jsonschema:"true only when it ended OK"`
	Started    string `json:"started"               jsonschema:"when it started, in RFC 3339"`
	Ended      string `json:"ended,omitempty"       jsonschema:"when it ended, in RFC 3339; absent while it runs"`
	Datastore  string `json:"datastore,omitempty"   jsonschema:"the datastore it was about, when it was about one"`
	BackupType string `json:"backup_type,omitempty" jsonschema:"for a backup or a restore, the kind of guest: vm, ct or host"`
	BackupID   string `json:"backup_id,omitempty"   jsonschema:"for a backup or a restore, the guest's number or the host's name"`
}

// running is a task's status while it runs, which the server gives as none.
const running = "running"

// aboutDatastore are the kinds of task whose worker_id starts with the datastore they are about.
var aboutDatastore = []string{"backup", "reader", "verify", "verify_group", "verify_snapshot", "verificationjob", "garbage_collection", "prune", "prunejob", "create-datastore", "delete-datastore", "mount-datastore", "unmount-datastore", "delete-group", "delete-namespace"}

// taskOf is a task as the tools give it: the host name from its ID, where the list says localhost, and what it was about read from its worker_id.
func taskOf(upid, node, kind, workerID, user, status string, started, ended int64) task {
	t := task{UPID: upid, Node: node, Type: kind, WorkerID: workerID, User: user, Status: status, OK: ok(status), Started: unix(started), Ended: unix(ended)}
	if id, err := pbs.ParseUPID(upid); err == nil {
		t.Node = id.Node
		if t.Started == "" {
			t.Started = when(id.Started)
		}
	}
	if t.Status == "" {
		t.Status = running
	}

	switch {
	case kind == "syncjob":
		// remote:remote-store:store:namespace:job, with - for a copy within the server
		if parts := strings.Split(workerID, ":"); len(parts) >= 3 {
			t.Datastore = parts[2]
		}
	case slices.Contains(aboutDatastore, kind):
		store, rest, _ := strings.Cut(workerID, ":")
		t.Datastore = store
		if backupType, id, grouped := strings.Cut(rest, "/"); grouped && slices.Contains([]string{"vm", "ct", "host"}, backupType) {
			t.BackupType = backupType
			t.BackupID, _, _ = strings.Cut(id, "/")
		}
	}

	return t
}

// startedTask is a task just started, as its ID describes it: running, with nothing more to ask the server.
func startedTask(upid string) task {
	id, err := pbs.ParseUPID(upid)
	if err != nil {
		return task{UPID: upid, Status: running}
	}

	return taskOf(upid, id.Node, id.Type, id.ID, id.User, "", 0, 0)
}

// taskNow is where a task stands: running, or how it ended.
func (r *registry) taskNow(ctx context.Context, upid string) (task, error) {
	status, err := client.Record(r.pbs.GetNodesByNodeTasksByUpidStatus(ctx, node, upid))
	if err != nil {
		return task{}, fmt.Errorf("asking where %s stands: %w", upid, err)
	}
	exit := status.Exitstatus
	if status.Status == running {
		exit = ""
	}

	return taskOf(status.Upid, status.Node, status.Type, status.Id, status.User, exit, status.Starttime, status.Endtime), nil
}

// waitFor follows a task until it ends or the wait is over, and is where it stands then: one still running after the wait is answered as running. A
// server that cannot say where a task stands, or calls it unknown, is asked again until the wait is over: one under load can lose track of a task
// for a moment.
func (r *registry) waitFor(ctx context.Context, upid string, wait time.Duration) (task, error) {
	deadline := time.Now().Add(wait)
	for {
		t, err := r.taskNow(ctx, upid)
		if !time.Now().Before(deadline) || (err == nil && t.Status != running && t.Status != "unknown") {
			return t, err
		}

		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// taskIn are the tasks a list is of.
type taskIn struct {
	Type      string `json:"type,omitempty"      jsonschema:"only tasks of this kind: backup, reader, garbage_collection, verificationjob, prunejob, syncjob and so on"`
	Datastore string `json:"datastore,omitempty" jsonschema:"only tasks about this datastore"`
	Running   bool   `json:"running,omitempty"   jsonschema:"only tasks still running"`
	Failed    bool   `json:"failed,omitempty"    jsonschema:"only tasks that ended other than OK: with warnings, unknown or an error"`
	User      string `json:"user,omitempty"      jsonschema:"only tasks this user or token started"`
	Since     string `json:"since,omitempty"     jsonschema:"only tasks started at this time or later, in RFC 3339; 7 days ago unless given"`
	Until     string `json:"until,omitempty"     jsonschema:"only tasks started before this time, in RFC 3339"`
	mcpregistry.PageIn
}

// defaultTaskDays is how far back a list of tasks goes unless told.
const defaultTaskDays = 7

// tasks are the tasks the server has a record of, newest first, as in says.
func (r *registry) tasks(ctx context.Context, in taskIn) ([]task, error) {
	sinceSeconds := time.Now().Add(-defaultTaskDays * 24 * time.Hour).Unix()
	if in.Since != "" {
		var err error
		if sinceSeconds, err = parseTime("since", in.Since); err != nil {
			return nil, err
		}
	}
	// every task in the window at once, which is cheap: the server reads its records newest first and stops at since. Its count of them is not
	// one: it is how many it read past start, and one more when there are more
	opts := pbs.GetNodesByNodeTasksOptions{Since: &sinceSeconds, Limit: new(int64(0)), Typefilter: in.Type, Store: in.Datastore, Userfilter: in.User}
	if in.Until != "" {
		until, err := parseTime("until", in.Until)
		if err != nil {
			return nil, err
		}
		opts.Until = &until
	}
	if in.Running {
		opts.Running = new(true)
	}
	if in.Failed {
		opts.Errors = new(true)
	}

	listed, err := r.pbs.GetNodesByNodeTasks(ctx, node, opts)
	if err != nil {
		return nil, fmt.Errorf("listing the tasks: %w", err)
	}
	out := make([]task, 0, len(listed.Answer))
	for _, t := range listed.Answer {
		// the server keeps a kind that holds the one asked for, a tape-backup for backup, so the kind is matched whole here
		if in.Type != "" && t.WorkerType != in.Type {
			continue
		}
		out = append(out, taskOf(t.Upid, t.Node, t.WorkerType, t.WorkerId, t.User, t.Status, t.Starttime, t.Endtime))
	}
	// newest first, which the audit of tasks counts on
	slices.SortStableFunc(out, func(a, b task) int { return cmp.Compare(b.Started, a.Started) })

	return out, nil
}

// taskLog is a task's log, a page of its lines.
type taskLog struct {
	Lines []string `json:"lines" jsonschema:"the lines, each as the server wrote it, most with the time first"`
	mcpregistry.PageOut
}

// logOf is a page of a task's log: offset lines skipped, and limit lines read, or the default.
func (r *registry) logOf(ctx context.Context, upid string, in mcpregistry.PageIn) (taskLog, error) {
	limit := mcpregistry.LimitOr(in.Limit, mcpregistry.DefaultLimit)
	log, err := r.pbs.ReadTaskLog(ctx, upid, in.Offset+1, limit)
	if err != nil {
		return taskLog{}, fmt.Errorf("reading the log of %s: %w", upid, err)
	}

	out := taskLog{Lines: make([]string, 0, len(log.Lines))}
	for _, line := range log.Lines {
		out.Lines = append(out.Lines, line.T)
	}
	out.PageOut = mcpregistry.Paged(in.Offset, len(out.Lines), log.Total)

	return out, nil
}

// upidIn names a task.
type upidIn struct {
	UPID string `json:"upid" jsonschema:"the task's ID, as task_list gives it: UPID:node:...:"`
}

// checked refuses a task's ID that is not one, with the reason.
func (in upidIn) checked() error {
	if in.UPID == "" {
		return errors.New("upid is required: a task's ID, as task_list gives it")
	}
	_, err := pbs.ParseUPID(in.UPID)

	return err
}

// tailLines is how many of a task's last lines task_get gives.
const tailLines = 20

func registerTaskTools(r *registry) {
	type taskListOut struct {
		Tasks []task `json:"tasks" jsonschema:"the tasks, newest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "task_list",
		Description: "List what the server did and is doing, newest first: backups and restores, garbage collections, verifies, prunes and copies, each with who started it, when, and how it ended. Covers the last 7 days unless since says otherwise; narrow it by type, datastore, user, or to the ones still running or that did not end OK.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in taskIn) (*mcp.CallToolResult, taskListOut, error) {
		all, err := r.tasks(ctx, in)
		if err != nil {
			return nil, taskListOut{}, err
		}

		out := taskListOut{}
		out.Tasks, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type taskGetOut struct {
		task
		LogLines  int      `json:"log_lines"  jsonschema:"how many lines its log has: task_log reads them"`
		LastLines []string `json:"last_lines" jsonschema:"the last lines of its log, where a task says how it ended and why"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "task_get",
		Description: "Say where one task stands: whether it is running or how it ended, when it started and ended, and the last lines of its log, which say why it failed when it did. task_log reads the rest of the log.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in upidIn) (*mcp.CallToolResult, taskGetOut, error) {
		if err := in.checked(); err != nil {
			return nil, taskGetOut{}, err
		}

		now, err := r.taskNow(ctx, in.UPID)
		if err != nil {
			return nil, taskGetOut{}, err
		}
		out := taskGetOut{task: now}

		// the last lines, read from where they start: the log is read once for its length, and again only when it is longer than that
		head, err := r.pbs.ReadTaskLog(ctx, in.UPID, 1, tailLines)
		if err != nil {
			return nil, taskGetOut{}, fmt.Errorf("reading the log of %s: %w", in.UPID, err)
		}
		lines := head.Lines
		if head.Total > tailLines {
			tail, err := r.pbs.ReadTaskLog(ctx, in.UPID, head.Total-tailLines+1, tailLines)
			if err != nil {
				return nil, taskGetOut{}, fmt.Errorf("reading the log of %s: %w", in.UPID, err)
			}
			lines = tail.Lines
		}
		out.LogLines = head.Total
		out.LastLines = make([]string, 0, len(lines))
		for _, line := range lines {
			out.LastLines = append(out.LastLines, line.T)
		}

		return nil, out, nil
	})

	type taskLogIn struct {
		upidIn
		mcpregistry.PageIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "task_log",
		Description: "Read a task's log, a page of lines at a time from the first: what a backup, verify, prune, copy or garbage collection did, step by step, and where it went wrong. A backup's first line names the backup it made, namespace and all.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in taskLogIn) (*mcp.CallToolResult, taskLog, error) {
		if err := in.checked(); err != nil {
			return nil, taskLog{}, err
		}

		out, err := r.logOf(ctx, in.UPID, in.PageIn)
		if err != nil {
			return nil, taskLog{}, err
		}

		return nil, out, nil
	})
}
