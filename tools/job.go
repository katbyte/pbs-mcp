package tools

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// lastRun is when a job runs and how its last run went, which every kind of job gives the same way.
type lastRun struct {
	Schedule      string `json:"schedule,omitempty"        jsonschema:"when it runs, as a calendar event such as daily or sat 02:00; absent when it runs only when asked"`
	NextRun       string `json:"next_run,omitempty"        jsonschema:"when it runs next, in RFC 3339"`
	LastRunStatus string `json:"last_run_status,omitempty" jsonschema:"how its last run went: running, OK, WARNINGS: n, unknown, or the error; absent when it has not run"`
	LastRunOK     bool   `json:"last_run_ok"               jsonschema:"true only when its last run ended OK"`
	LastRunEnded  string `json:"last_run_ended,omitempty"  jsonschema:"when its last run ended, in RFC 3339"`
	LastRunUPID   string `json:"last_run_upid,omitempty"   jsonschema:"the task of its last run, which task_get and task_log take"`
}

// lastRunOf is a job's runs as the server gives them: a run with no end is still going.
func lastRunOf(schedule string, next int64, state string, ended int64, upid string) lastRun {
	if upid != "" && state == "" && ended == 0 {
		state = running
	}

	return lastRun{Schedule: schedule, NextRun: unix(next), LastRunStatus: state, LastRunOK: ok(state), LastRunEnded: unix(ended), LastRunUPID: upid}
}

// depth is how far below its namespace a job reaches, as an answer gives it: absent for every namespace under it, which the server leaves it out
// for, and 0 for none.
type depth = *int64

// gcJob is a datastore's garbage collection: what clears out the data no backup uses any more.
type gcJob struct {
	Datastore       string `json:"datastore"`
	DiskBytes       int64  `json:"disk_bytes"                 jsonschema:"how much its backups take on disk, what they share counted once, as of the last run"`
	BackupBytes     int64  `json:"backup_bytes"               jsonschema:"how much its backups hold before what they share is counted once, as of the last run"`
	Deduplication   string `json:"deduplication,omitempty"    jsonschema:"how many times over what is on disk is used, e.g. 12.5: backup_bytes over disk_bytes"`
	PendingBytes    int64  `json:"pending_bytes"              jsonschema:"data no backup used at the last run that was too new to remove then: the next run frees it"`
	RemovedBytes    int64  `json:"removed_bytes"              jsonschema:"what the last run freed"`
	StillBad        int64  `json:"still_bad,omitempty"        jsonschema:"pieces of data a verify found damaged that a backup still uses: those backups cannot be restored whole"`
	DurationSeconds int64  `json:"duration_seconds,omitempty" jsonschema:"how long the last run took"`
	lastRun
}

// gcJobs are every datastore's garbage collection, by datastore.
func (r *registry) gcJobs(ctx context.Context) ([]gcJob, error) {
	listed, err := r.pbs.GetAdminGc(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the garbage collections: %w", err)
	}

	out := make([]gcJob, 0, len(listed.Answer))
	for _, g := range listed.Answer {
		j := gcJob{
			Datastore: g.Store, DiskBytes: g.DiskBytes, BackupBytes: g.IndexDataBytes, PendingBytes: g.PendingBytes, RemovedBytes: g.RemovedBytes, StillBad: g.StillBad, DurationSeconds: g.Duration,
			lastRun: lastRunOf(g.Schedule, g.NextRun, g.LastRunState, g.LastRunEndtime, g.Upid),
		}
		if g.DiskBytes > 0 {
			j.Deduplication = fmt.Sprintf("%.1f", float64(g.IndexDataBytes)/float64(g.DiskBytes))
		}
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b gcJob) int { return cmp.Compare(a.Datastore, b.Datastore) })

	return out, nil
}

// verifyJob checks that backups can still be read whole, on a schedule.
type verifyJob struct {
	ID                string `json:"id"                            jsonschema:"the job's name, which verify_job_run takes"`
	Datastore         string `json:"datastore"`
	Namespace         string `json:"namespace,omitempty"           jsonschema:"the namespace it starts at; the datastore's top level when absent"`
	MaxDepth          depth  `json:"max_depth,omitempty"           jsonschema:"how many levels of namespaces below its own it reaches; absent for all of them, 0 for its own alone"`
	SkipVerified      bool   `json:"skip_verified,omitempty"       jsonschema:"backups found good before are not checked again, unless their check is older than outdated_after_days"`
	OutdatedAfterDays int64  `json:"outdated_after_days,omitempty" jsonschema:"how old a check may be before a backup is checked again; with skip_verified and none, a backup found good once is never checked again"`
	Comment           string `json:"comment,omitempty"`
	lastRun
}

// verifyJobs are the verify jobs, by name.
func (r *registry) verifyJobs(ctx context.Context) ([]verifyJob, error) {
	listed, err := r.pbs.GetAdminVerify(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the verify jobs: %w", err)
	}

	out := make([]verifyJob, 0, len(listed.Answer))
	for _, v := range listed.Answer {
		j := verifyJob{
			ID: v.Id, Datastore: v.Store, Namespace: v.Ns, MaxDepth: v.MaxDepth, SkipVerified: onUnlessSet(v.IgnoreVerified), OutdatedAfterDays: v.OutdatedAfter, Comment: v.Comment,
			lastRun: lastRunOf(v.Schedule, v.NextRun, v.LastRunState, v.LastRunEndtime, v.LastRunUpid),
		}
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b verifyJob) int { return cmp.Compare(a.ID, b.ID) })

	return out, nil
}

// keep is how many backups a prune keeps of each group: the newest n, and the newest of each of the last n hours, days and so on.
type keep struct {
	Last    int64 `json:"last,omitempty"    jsonschema:"the newest backups, however close together"`
	Hourly  int64 `json:"hourly,omitempty"  jsonschema:"the newest backup of each of this many hours"`
	Daily   int64 `json:"daily,omitempty"   jsonschema:"the newest backup of each of this many days"`
	Weekly  int64 `json:"weekly,omitempty"  jsonschema:"the newest backup of each of this many weeks"`
	Monthly int64 `json:"monthly,omitempty" jsonschema:"the newest backup of each of this many months"`
	Yearly  int64 `json:"yearly,omitempty"  jsonschema:"the newest backup of each of this many years"`
}

// any says whether it has a rule at all: a prune with none keeps every backup.
func (k keep) any() bool { return k != keep{} }

// pruneJob removes the backups its rules no longer keep, on a schedule.
type pruneJob struct {
	ID        string `json:"id"                  jsonschema:"the job's name, which prune_job_run takes"`
	Datastore string `json:"datastore"`
	Namespace string `json:"namespace,omitempty" jsonschema:"the namespace it starts at; the datastore's top level when absent"`
	MaxDepth  depth  `json:"max_depth,omitempty" jsonschema:"how many levels of namespaces below its own it reaches; absent for all of them, 0 for its own alone"`
	Keep      keep   `json:"keep"                jsonschema:"what it keeps of each backup group; every backup not kept, and not protected, is removed"`
	Disabled  bool   `json:"disabled,omitempty"  jsonschema:"switched off: it does not run on its schedule"`
	Comment   string `json:"comment,omitempty"`
	lastRun
}

// pruneJobs are the prune jobs, by name.
func (r *registry) pruneJobs(ctx context.Context) ([]pruneJob, error) {
	listed, err := r.pbs.GetAdminPrune(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the prune jobs: %w", err)
	}

	out := make([]pruneJob, 0, len(listed.Answer))
	for _, p := range listed.Answer {
		j := pruneJob{
			ID: p.Id, Datastore: p.Store, Namespace: p.Ns, MaxDepth: p.MaxDepth, Disabled: p.Disable, Comment: p.Comment, Keep: keep{Last: p.KeepLast, Hourly: p.KeepHourly, Daily: p.KeepDaily, Weekly: p.KeepWeekly, Monthly: p.KeepMonthly, Yearly: p.KeepYearly},
			lastRun: lastRunOf(p.Schedule, p.NextRun, p.LastRunState, p.LastRunEndtime, p.LastRunUpid),
		}
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b pruneJob) int { return cmp.Compare(a.ID, b.ID) })

	return out, nil
}

// syncJob copies backups between datastores, here or on another server, on a schedule.
type syncJob struct {
	ID              string   `json:"id"                         jsonschema:"the job's name, which sync_job_run takes"`
	Direction       string   `json:"direction"                  jsonschema:"pull copies from remote_store to datastore; push copies from datastore to remote_store"`
	Datastore       string   `json:"datastore"                  jsonschema:"the datastore on this server"`
	Namespace       string   `json:"namespace,omitempty"        jsonschema:"the namespace on this server"`
	Remote          string   `json:"remote,omitempty"           jsonschema:"the other server, by the name remote_list gives it; absent for a copy between two datastores of this one"`
	RemoteStore     string   `json:"remote_store"               jsonschema:"the datastore on the other side"`
	RemoteNamespace string   `json:"remote_namespace,omitempty" jsonschema:"the namespace on the other side"`
	MaxDepth        depth    `json:"max_depth,omitempty"        jsonschema:"how many levels of namespaces below its own it reaches; absent for all of them, 0 for its own alone"`
	GroupFilter     []string `json:"group_filter,omitempty"     jsonschema:"the groups it copies, as the server writes them: group:vm/100, type:ct, regex:..., exclude:...; every group when absent"`
	RemoveVanished  bool     `json:"remove_vanished,omitempty"  jsonschema:"removes the backups that are gone from where it copies from: a mistake there is copied too"`
	TransferLast    int64    `json:"transfer_last,omitempty"    jsonschema:"copies only each group's newest this many backups"`
	VerifiedOnly    bool     `json:"verified_only,omitempty"    jsonschema:"copies only backups a verify found good"`
	EncryptedOnly   bool     `json:"encrypted_only,omitempty"   jsonschema:"copies only encrypted backups"`
	Owner           string   `json:"owner,omitempty"            jsonschema:"who the copies belong to, for a pull"`
	RateIn          string   `json:"rate_in,omitempty"          jsonschema:"the most it reads at, such as 10 MiB"`
	RateOut         string   `json:"rate_out,omitempty"         jsonschema:"the most it sends at, such as 10 MiB"`
	Comment         string   `json:"comment,omitempty"`
	lastRun
}

// pull is the way a job copies when it says none.
const pull = "pull"

// syncJobs are the sync jobs, both ways, by name.
func (r *registry) syncJobs(ctx context.Context) ([]syncJob, error) {
	listed, err := r.pbs.GetAdminSync(ctx, pbs.GetAdminSyncOptions{SyncDirection: "all"})
	if err != nil {
		return nil, fmt.Errorf("listing the sync jobs: %w", err)
	}

	out := make([]syncJob, 0, len(listed.Answer))
	for _, s := range listed.Answer {
		j := syncJob{
			ID: s.Id, Direction: cmp.Or(s.SyncDirection, pull), Datastore: s.Store, Namespace: s.Ns, Remote: s.Remote, RemoteStore: s.RemoteStore, RemoteNamespace: s.RemoteNs, MaxDepth: s.MaxDepth, GroupFilter: s.GroupFilter, RemoveVanished: s.RemoveVanished, TransferLast: s.TransferLast, VerifiedOnly: s.VerifiedOnly, EncryptedOnly: s.EncryptedOnly, Owner: s.Owner, RateIn: s.RateIn, RateOut: s.RateOut, Comment: s.Comment,
			lastRun: lastRunOf(s.Schedule, s.NextRun, s.LastRunState, s.LastRunEndtime, s.LastRunUpid),
		}
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b syncJob) int { return cmp.Compare(a.ID, b.ID) })

	return out, nil
}

// remote is another Proxmox Backup Server this one copies backups from or to.
type remote struct {
	Name        string `json:"name"                  jsonschema:"its name here, which a sync job's remote gives"`
	Host        string `json:"host"                  jsonschema:"its address"`
	Port        int64  `json:"port,omitempty"        jsonschema:"its port; 8007 when absent"`
	AuthID      string `json:"auth_id"               jsonschema:"the user or token this server signs in to it as"`
	Fingerprint string `json:"fingerprint,omitempty" jsonschema:"the fingerprint of the certificate it must show; absent when its certificate is trusted by who signed it"`
	Comment     string `json:"comment,omitempty"`
}

// remotes are the other servers, by name.
func (r *registry) remotes(ctx context.Context) ([]remote, error) {
	listed, err := r.pbs.GetConfigRemote(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the other servers: %w", err)
	}

	out := make([]remote, 0, len(listed.Answer))
	for _, m := range listed.Answer {
		out = append(out, remote{Name: m.Name, Host: m.Host, Port: m.Port, AuthID: m.AuthId, Fingerprint: m.Fingerprint, Comment: m.Comment})
	}
	slices.SortFunc(out, func(a, b remote) int { return cmp.Compare(a.Name, b.Name) })

	return out, nil
}

// datastoreIn narrows a list to one datastore.
type datastoreIn struct {
	Datastore string `json:"datastore,omitempty" jsonschema:"only the jobs of this datastore"`
	mcpregistry.PageIn
}

// ofDatastore is the items of one datastore, or every one when none is named.
func ofDatastore[T any](all []T, store string, of func(T) string) []T {
	if store == "" {
		return all
	}

	return slices.DeleteFunc(all, func(t T) bool { return of(t) != store })
}

func registerJobTools(r *registry) {
	type gcJobListOut struct {
		GarbageCollections []gcJob `json:"garbage_collections"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "gc_job_list",
		Description: "List each datastore's garbage collection, which frees the space of data no backup uses any more: when it runs, how its last run went, how much it freed and how much waits for the next, and how much the datastore's backups share. Removing or pruning a backup frees nothing until it runs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreIn) (*mcp.CallToolResult, gcJobListOut, error) {
		all, err := r.gcJobs(ctx)
		if err != nil {
			return nil, gcJobListOut{}, err
		}

		out := gcJobListOut{}
		out.GarbageCollections, out.PageOut = mcpregistry.Page(ofDatastore(all, in.Datastore, func(j gcJob) string { return j.Datastore }), in.PageIn)

		return nil, out, nil
	})

	type verifyJobListOut struct {
		VerifyJobs []verifyJob `json:"verify_jobs"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "verify_job_list",
		Description: "List the verify jobs, which read backups back to check they can still be restored whole: where each looks, when it runs, and how its last run went. A failed run means some backup it read is damaged: its task_log says which.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreIn) (*mcp.CallToolResult, verifyJobListOut, error) {
		all, err := r.verifyJobs(ctx)
		if err != nil {
			return nil, verifyJobListOut{}, err
		}

		out := verifyJobListOut{}
		out.VerifyJobs, out.PageOut = mcpregistry.Page(ofDatastore(all, in.Datastore, func(j verifyJob) string { return j.Datastore }), in.PageIn)

		return nil, out, nil
	})

	type pruneJobListOut struct {
		PruneJobs []pruneJob `json:"prune_jobs"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "prune_job_list",
		Description: "List the prune jobs, which remove the backups their rules no longer keep: where each reaches, how many of each group it keeps by hour, day, week, month and year, when it runs, and how its last run went.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreIn) (*mcp.CallToolResult, pruneJobListOut, error) {
		all, err := r.pruneJobs(ctx)
		if err != nil {
			return nil, pruneJobListOut{}, err
		}

		out := pruneJobListOut{}
		out.PruneJobs, out.PageOut = mcpregistry.Page(ofDatastore(all, in.Datastore, func(j pruneJob) string { return j.Datastore }), in.PageIn)

		return nil, out, nil
	})

	type syncJobListOut struct {
		SyncJobs []syncJob `json:"sync_jobs"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "sync_job_list",
		Description: "List the sync jobs, which copy backups from another datastore or server, or push them to one: which way each copies, from where to where, what it copies, when it runs, and how its last run went. A token without Remote.Audit does not see the jobs that copy from another server.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreIn) (*mcp.CallToolResult, syncJobListOut, error) {
		all, err := r.syncJobs(ctx)
		if err != nil {
			return nil, syncJobListOut{}, err
		}

		out := syncJobListOut{}
		out.SyncJobs, out.PageOut = mcpregistry.Page(ofDatastore(all, in.Datastore, func(j syncJob) string { return j.Datastore }), in.PageIn)

		return nil, out, nil
	})

	type remoteListOut struct {
		Remotes []remote `json:"remotes"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "remote_list",
		Description: "List the other Proxmox Backup Servers this one copies backups from or to: each one's address, who this server signs in as, and the certificate it must show.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, remoteListOut, error) {
		all, err := r.remotes(ctx)
		if err != nil {
			return nil, remoteListOut{}, err
		}

		out := remoteListOut{}
		out.Remotes, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})
}
