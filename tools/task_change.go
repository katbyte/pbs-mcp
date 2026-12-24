package tools

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerTaskChanges(r *registry) {
	type taskStopIn struct {
		upidIn
		DryRun bool `json:"dry_run,omitempty" jsonschema:"say what would be stopped and stop nothing"`
	}
	type taskStopOut struct {
		changed
		Stopped bool  `json:"stopped" jsonschema:"true when this call asked the task to stop"`
		Task    *task `json:"task"    jsonschema:"the task as it stood when asked: running, or how it had ended when it already had"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "task_stop",
		Description: "Stop a running task: a backup, restore, verify, prune, copy or garbage collection. What it was doing is left undone: a backup stopped is no backup, and a copy stopped has copied only part. A task that has already ended is left as it is. A task takes a moment to stop, which task_get shows. dry_run says what would be stopped.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in taskStopIn) (*mcp.CallToolResult, taskStopOut, error) {
		if err := in.checked(); err != nil {
			return nil, taskStopOut{}, err
		}
		out := taskStopOut{Changes: []string{}, DryRun: in.DryRun}

		t, err := r.taskNow(ctx, in.UPID)
		if err != nil {
			return nil, out, err
		}
		out.Task = &t
		if t.Status != running {
			out.noted("the task had already ended, so nothing was stopped")

			return nil, out, nil
		}
		out.did("would stop the %s task %s", "asked the %s task %s to stop", t.Type, orNothing(t.WorkerID, in.UPID))
		if in.DryRun {
			return nil, out, nil
		}

		if _, err := r.pbs.DeleteNodesByNodeTasksByUpid(ctx, node, in.UPID); err != nil {
			return nil, out, fmt.Errorf("stopping %s: %w", in.UPID, err)
		}
		out.Stopped = true
		out.noted("it ends once it notices, which task_get shows")

		return nil, out, nil
	})
}
