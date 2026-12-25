package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// jobIn names a job to run.
type jobIn struct {
	ID     string `json:"id"                jsonschema:"the job's name, as its list gives it"`
	DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be run and run nothing"`
}

// jobRunOut is what running a job answers: the task it started, in the shape pve-mcp answers one too.
type jobRunOut struct {
	changed
	Task *task `json:"task,omitempty" jsonschema:"the task the run started: its upid is what task_get follows and task_stop stops; absent on a dry run"`
}

// found is the job named id among all, refused with the names there are when there is none.
func found[T any](all []T, id, kind string, of func(T) string) (T, error) {
	i := slices.IndexFunc(all, func(t T) bool { return of(t) == id })
	if i < 0 {
		var none T
		names := make([]string, 0, len(all))
		for _, t := range all {
			names = append(names, of(t))
		}
		if len(names) == 0 {
			return none, fmt.Errorf("there is no %s %q: there are none the token may see", kind, id)
		}

		return none, fmt.Errorf("there is no %s %q: there are %s", kind, id, strings.Join(names, ", "))
	}

	return all[i], nil
}

// notRunning refuses to start what is running already.
func notRunning(what string, last lastRun) error {
	if last.LastRunStatus == running {
		return fmt.Errorf("%s is running now, as task %s: task_get follows it", what, last.LastRunUPID)
	}

	return nil
}

// started notes the task a run started, or refuses an answer that names none.
func (out *jobRunOut) started(what string, upid *string, err error) error {
	if err != nil {
		return fmt.Errorf("%s was not started: %w", what, err)
	}
	if upid == nil || *upid == "" {
		return fmt.Errorf("the server started %s and did not say as which task: task_list finds it", what)
	}
	t := startedTask(*upid)
	out.Task = &t
	out.noted("it runs in the background: task_get with its upid says how it goes")

	return nil
}

// reach is where a job looks, in words: a datastore, a namespace in it, and how far below.
func reach(store, ns string, levels depth) string {
	where := inNamespace(store, ns)
	switch {
	case levels == nil:
		return where + " and every namespace under it"
	case *levels == 0:
		return where + " alone"
	case *levels == 1:
		return where + " and the namespaces just under it"
	default:
		return fmt.Sprintf("%s and %d levels of namespaces under it", where, *levels)
	}
}

func registerJobChanges(r *registry) {
	type gcRunIn struct {
		Datastore string `json:"datastore"         jsonschema:"the datastore, by name, as datastore_list gives it"`
		DryRun    bool   `json:"dry_run,omitempty" jsonschema:"say what would be run and run nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "gc_run",
		Description: "Run a datastore's garbage collection now, as it runs on its schedule: it frees the space of data no backup uses any more, such as after a prune or a backup removed. Data that stopped being used less than a day ago is left for the next run. It reads every backup's index, so it takes a while on a large datastore. dry_run says what would be run.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in gcRunIn) (*mcp.CallToolResult, jobRunOut, error) {
		if in.Datastore == "" {
			return nil, jobRunOut{}, errors.New("datastore is required: a datastore's name, as datastore_list gives it")
		}
		all, err := r.gcJobs(ctx)
		if err != nil {
			return nil, jobRunOut{}, err
		}
		gc, err := found(all, in.Datastore, "datastore", func(j gcJob) string { return j.Datastore })
		if err != nil {
			return nil, jobRunOut{}, err
		}
		what := "the garbage collection of " + in.Datastore
		if err := notRunning(what, gc.lastRun); err != nil {
			return nil, jobRunOut{}, err
		}

		out := jobRunOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would start %s: %s waits from its last run", "started %s: %s waits from its last run", what, sized(gc.PendingBytes))
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAdminDatastoreByStoreGc(ctx, in.Datastore)
		if err := out.started(what, res.Answer, err); err != nil {
			return nil, jobRunOut{}, err
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "verify_job_run",
		Description: "Run a verify job now, as it runs on its schedule: it reads the backups it reaches back to check each can still be restored whole, and marks each as found good or bad. It reads everything it checks, so it takes a while and slows the datastore meanwhile. dry_run says what would be run.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, jobRunOut, error) {
		all, err := r.verifyJobs(ctx)
		if err != nil {
			return nil, jobRunOut{}, err
		}
		job, err := found(all, in.ID, "verify job", func(j verifyJob) string { return j.ID })
		if err != nil {
			return nil, jobRunOut{}, err
		}
		what := "the verify job " + job.ID
		if err := notRunning(what, job.lastRun); err != nil {
			return nil, jobRunOut{}, err
		}

		out := jobRunOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would start %s, which checks the backups in %s", "started %s, which checks the backups in %s", what, reach(job.Datastore, job.Namespace, job.MaxDepth))
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAdminVerifyByIdRun(ctx, job.ID)
		if err := out.started(what, res.Answer, err); err != nil {
			return nil, jobRunOut{}, err
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "prune_job_run",
		Description: "Run a prune job now, as it runs on its schedule: it removes, for good, every backup it reaches that its rules no longer keep and that is not protected. Their space is freed by the next garbage collection. A job switched off runs all the same when asked. dry_run says what would be run and by which rules.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, jobRunOut, error) {
		all, err := r.pruneJobs(ctx)
		if err != nil {
			return nil, jobRunOut{}, err
		}
		job, err := found(all, in.ID, "prune job", func(j pruneJob) string { return j.ID })
		if err != nil {
			return nil, jobRunOut{}, err
		}
		what := "the prune job " + job.ID
		if err := notRunning(what, job.lastRun); err != nil {
			return nil, jobRunOut{}, err
		}

		out := jobRunOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would start %s, which removes the backups in %s that it does not keep: %s", "started %s, which removes the backups in %s that it does not keep: %s", what, reach(job.Datastore, job.Namespace, job.MaxDepth), job.Keep)
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAdminPruneByIdRun(ctx, job.ID)
		if err := out.started(what, res.Answer, err); err != nil {
			return nil, jobRunOut{}, err
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "sync_job_run",
		Description: "Run a sync job now, as it runs on its schedule: it copies the backups it is set to from one datastore or server to the other. One set to remove what vanished also removes, on the side it copies to, the backups gone from the side it copies from. dry_run says what would be run.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, jobRunOut, error) {
		all, err := r.syncJobs(ctx)
		if err != nil {
			return nil, jobRunOut{}, err
		}
		job, err := found(all, in.ID, "sync job", func(j syncJob) string { return j.ID })
		if err != nil {
			return nil, jobRunOut{}, err
		}
		what := "the sync job " + job.ID
		if err := notRunning(what, job.lastRun); err != nil {
			return nil, jobRunOut{}, err
		}

		out := jobRunOut{Changes: []string{}, DryRun: in.DryRun}
		from, to := job.other(), inNamespace(job.Datastore, job.Namespace)
		if job.Direction != pull {
			from, to = to, from
		}
		out.did("would start %s, which copies from %s to %s", "started %s, which copies from %s to %s", what, from, to)
		if job.RemoveVanished {
			out.noted("it also removes from %s the backups gone from %s", to, from)
		}
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAdminSyncByIdRun(ctx, job.ID)
		if err := out.started(what, res.Answer, err); err != nil {
			return nil, jobRunOut{}, err
		}

		return nil, out, nil
	})
}

// other is the side of a sync job that is not this server's datastore, in words.
func (j syncJob) other() string {
	where := inNamespace(j.RemoteStore, j.RemoteNamespace)
	if j.Remote == "" {
		return where
	}

	return where + " on " + j.Remote
}

// String is a prune's rules in words: last 3, daily 7.
func (k keep) String() string {
	if !k.any() {
		return "it has no rules, so it keeps every backup"
	}

	var rules []string
	for _, rule := range []struct {
		name string
		n    int64
	}{{"last", k.Last}, {"hourly", k.Hourly}, {"daily", k.Daily}, {"weekly", k.Weekly}, {"monthly", k.Monthly}, {"yearly", k.Yearly}} {
		if rule.n > 0 {
			rules = append(rules, fmt.Sprintf("%s %d", rule.name, rule.n))
		}
	}

	return "it keeps " + strings.Join(rules, ", ")
}
