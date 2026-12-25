package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// madeWait is how long a tool waits for the task it started unless told, and longestWait the most it may be told.
const (
	madeWait    = 2 * time.Minute
	longestWait = 600
)

// waitSchema is the wait argument, in words.
var waitSchema = map[string]any{"type": "integer", "description": "seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"}

// objectSchema is a tool's input: its arguments, those it needs, and no others.
func objectSchema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}

	return out
}

// taskOut is a write that started a task: what it did, and the task as it stood when the wait was over.
type taskOut struct {
	changed
	Task *task `json:"task,omitempty" jsonschema:"the task it started, as it stood once the wait was over: task_get follows one still running; absent on a dry run"`
}

// followed waits for a task a write started, noting how it went: an error when it failed, and a note when it is still running.
func (r *registry) followed(ctx context.Context, out *changed, what string, upid *string, err error, wait int) (*task, error) {
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if upid == nil || *upid == "" {
		return nil, fmt.Errorf("the server started on %s and did not say as which task: task_list finds it", what)
	}

	t, err := r.waitFor(ctx, *upid, mcpregistry.WaitFor(min(wait, longestWait), madeWait))
	if err != nil {
		started := startedTask(*upid)
		out.noted("where the task stands could not be read (%v): task_get follows it", err)

		return &started, nil
	}
	switch {
	case t.Status == running:
		out.noted("it is still running: task_get with its upid says how it goes")
	case t.Status == "unknown":
		out.noted("the server lost track of the task, so how it ended is not known: task_get with its upid may say")
	case !t.OK && !strings.HasPrefix(t.Status, "WARNINGS"):
		return &t, fmt.Errorf("%s failed: %s (task %s)", what, t.Status, t.UPID)
	}

	return &t, nil
}

// datastoreSettings are the settings a new datastore takes beside its name and folder.
func datastoreSettings() map[string]setting {
	return settingsOf("POST /config/datastore", "name", "path")
}

func registerDatastoreChanges(r *registry) {
	type datastoreCreateIn struct {
		Datastore string         `json:"datastore"`
		Path      string         `json:"path"`
		Settings  map[string]any `json:"settings,omitempty"`
		Wait      int            `json:"wait,omitempty"`
		DryRun    bool           `json:"dry_run,omitempty"`
	}
	type datastoreCreateOut struct {
		taskOut
		Settings map[string]any `json:"settings,omitempty" jsonschema:"the new datastore's settings, by the server's names for them; absent on a dry run and until it is made"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "datastore_create",
		Description: "Make a datastore: a folder on the server that keeps backups, with its schedules for garbage collection and pruning and its keep rules. A new folder is laid out for backups, which takes a while on a slow disk; reuse-datastore takes back one holding a datastore already. settings take the server's own names, as datastore_update takes them. dry_run says what would be made.",
		InputSchema: objectSchema(map[string]any{
			"datastore": map[string]any{"type": "string", "description": "the new datastore's name: 3 to 32 letters, digits, '.', '-' and '_'"},
			"path":      map[string]any{"type": "string", "description": "the folder on the server to keep its backups in, made when it is not there; on an S3 backend, where its local cache is kept"},
			"settings":  schemaOf(datastoreSettings(), "its other settings, by the server's names for them; one left out has its default"),
			"wait":      waitSchema,
			"dry_run":   map[string]any{"type": "boolean", "description": "say what would be made, and make nothing"},
		}, "datastore", "path"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreCreateIn) (*mcp.CallToolResult, datastoreCreateOut, error) {
		if in.Datastore == "" || in.Path == "" {
			return nil, datastoreCreateOut{}, errors.New("datastore and path are required: the new datastore's name, and the folder on the server it keeps its backups in")
		}
		listed, err := r.pbs.GetConfigDatastore(ctx)
		if err != nil {
			return nil, datastoreCreateOut{}, err
		}
		all := listed.Answer
		if slices.ContainsFunc(all, func(d pbs.GetConfigDatastoreAnswer) bool { return d.Name == in.Datastore }) {
			return nil, datastoreCreateOut{}, fmt.Errorf("there is a datastore %q already: datastore_update changes it", in.Datastore)
		}
		if i := slices.IndexFunc(all, func(d pbs.GetConfigDatastoreAnswer) bool { return d.Path == in.Path }); i >= 0 {
			return nil, datastoreCreateOut{}, fmt.Errorf("the datastore %s keeps its backups in %s already", all[i].Name, in.Path)
		}
		k := kind{noun: "datastore", field: "name"}
		if err := k.check(in.Settings, datastoreSettings(), ""); err != nil {
			return nil, datastoreCreateOut{}, err
		}

		out := datastoreCreateOut{Changes: []string{}, DryRun: in.DryRun}
		out.did("would make the datastore %s in %s%s", "made the datastore %s in %s%s", in.Datastore, in.Path, k.with(in.Settings))
		if in.DryRun {
			return nil, out, nil
		}

		body := maps.Clone(in.Settings)
		if body == nil {
			body = map[string]any{}
		}
		body["name"], body["path"] = in.Datastore, in.Path
		req, err := client.FromMap[pbs.PostConfigDatastoreRequest](body)
		if err != nil {
			return nil, datastoreCreateOut{}, err
		}
		res, err := r.pbs.PostConfigDatastore(ctx, req)
		what := "making the datastore " + in.Datastore
		if out.Task, err = r.followed(ctx, &out.changed, what, res.Answer, err, in.Wait); err != nil {
			return nil, datastoreCreateOut{}, err
		}
		if out.Task.Status != running {
			row, err := client.Record(r.pbs.GetConfigDatastoreByName(ctx, in.Datastore))
			if err != nil {
				return nil, datastoreCreateOut{}, fmt.Errorf("the datastore %s was made, and reading it back failed: %w", in.Datastore, err)
			}
			settings, err := client.ToMap(row)
			if err != nil {
				return nil, datastoreCreateOut{}, err
			}
			out.Settings = r.kindNamed("datastore").answer(settings, "")
		}

		return nil, out, nil
	})

	type datastoreDeleteIn struct {
		Datastore   string `json:"datastore"              jsonschema:"the datastore, by name, as datastore_list gives it"`
		DestroyData bool   `json:"destroy_data,omitempty" jsonschema:"remove its backups from the disk too; without it they stay in its folder, and datastore_create with reuse-datastore takes them back"`
		KeepJobs    bool   `json:"keep_jobs,omitempty"    jsonschema:"keep the verify, prune, sync and tape backup jobs that use it; without it they are removed with it"`
		Confirm     bool   `json:"confirm,omitempty"      jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
		Wait        int    `json:"wait,omitempty"         jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
	}
	type datastoreDeleteOut struct {
		removal
		Task *task `json:"task,omitempty" jsonschema:"the task that removes it, as it stood once the wait was over; absent without confirm"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "datastore_delete",
		Description: "Remove a datastore: its settings, and the jobs that use it unless keep_jobs. Its backups stay in its folder unless destroy_data, which removes them for good. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in datastoreDeleteIn) (*mcp.CallToolResult, datastoreDeleteOut, error) {
		if in.Datastore == "" {
			return nil, datastoreDeleteOut{}, errors.New("datastore is required: a datastore's name, as datastore_list gives it")
		}
		listed, err := r.pbs.GetConfigDatastore(ctx)
		if err != nil {
			return nil, datastoreDeleteOut{}, err
		}
		all := listed.Answer
		store, err := found(all, in.Datastore, "datastore", func(d pbs.GetConfigDatastoreAnswer) string { return d.Name })
		if err != nil {
			return nil, datastoreDeleteOut{}, err
		}

		out := datastoreDeleteOut{}
		out.goes("the datastore %s and its settings", store.Name)
		if !in.KeepJobs {
			var jobs []string
			if jobs, err = r.jobsUsing(ctx, store.Name); err != nil {
				return nil, datastoreDeleteOut{}, err
			}
			for _, job := range jobs {
				out.goes("%s", job)
			}
		}
		if in.DestroyData {
			var groups pbs.GetAdminDatastoreByStoreGroupsResponse
			if groups, err = r.pbs.GetAdminDatastoreByStoreGroups(ctx, store.Name); err != nil {
				return nil, datastoreDeleteOut{}, fmt.Errorf("counting the backups in %s: %w", store.Name, err)
			}
			backups := int64(0)
			for _, g := range groups.Answer {
				backups += g.BackupCount
			}
			out.goes("every backup in %s, for good: %d backups of %d guests and hosts outside any namespace, and all in its namespaces", store.Path, backups, len(groups.Answer))
		} else {
			out.Note = fmt.Sprintf("its backups stay in %s, where datastore_create with reuse-datastore takes them back", store.Path)
		}
		if !in.Confirm {
			out.Note = joined(out.Note, "nothing was removed: call again with confirm to remove it")

			return nil, out, nil
		}

		res, err := r.pbs.DeleteConfigDatastoreByName(ctx, store.Name, pbs.DeleteConfigDatastoreByNameOptions{DestroyData: new(in.DestroyData), KeepJobConfigs: new(in.KeepJobs)})
		var said changed
		if out.Task, err = r.followed(ctx, &said, "removing the datastore "+store.Name, res.Answer, err, in.Wait); err != nil {
			return nil, datastoreDeleteOut{}, err
		}
		out.done()
		out.Note = said.Note

		return nil, out, nil
	})

	type namespaceIn struct {
		Datastore string `json:"datastore"         jsonschema:"the datastore, by name, as datastore_list gives it"`
		Namespace string `json:"namespace"         jsonschema:"the namespace, with those above it: pve/cluster-a"`
		DryRun    bool   `json:"dry_run,omitempty" jsonschema:"say what would be made, and make nothing"`
	}
	type namespaceOut struct {
		changed
		Namespace string `json:"namespace" jsonschema:"the namespace, with those above it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "namespace_create",
		Description: "Make a namespace in a datastore: a folder of its own for backups, so one datastore can keep apart those of several clusters or hosts, which a token may then be given alone. The namespace above it must be there, and at most 7 deep. dry_run says what would be made.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in namespaceIn) (*mcp.CallToolResult, namespaceOut, error) {
		ns := strings.Trim(in.Namespace, "/")
		if in.Datastore == "" || ns == "" {
			return nil, namespaceOut{}, errors.New("datastore and namespace are required: the datastore's name, and the new namespace with those above it, such as pve/cluster-a")
		}
		have, err := r.namespaceNames(ctx, in.Datastore)
		if err != nil {
			return nil, namespaceOut{}, err
		}
		if slices.Contains(have, ns) {
			return nil, namespaceOut{}, fmt.Errorf("%s has a namespace %s already", in.Datastore, ns)
		}
		parent, name := path.Split(ns)
		parent = strings.TrimSuffix(parent, "/")
		if parent != "" && !slices.Contains(have, parent) {
			return nil, namespaceOut{}, fmt.Errorf("%s has no namespace %s to make %s in: make it first", in.Datastore, parent, name)
		}

		out := namespaceOut{Changes: []string{}, DryRun: in.DryRun, Namespace: ns}
		out.did("would make the namespace %s in %s", "made the namespace %s in %s", ns, in.Datastore)
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PostAdminDatastoreByStoreNamespace(ctx, in.Datastore, pbs.PostAdminDatastoreByStoreNamespaceRequest{Name: name, Parent: parent}); err != nil {
			return nil, namespaceOut{}, fmt.Errorf("the namespace %s was not made: %w", ns, err)
		}

		return nil, out, nil
	})

	type namespaceDeleteIn struct {
		Datastore     string `json:"datastore"                jsonschema:"the datastore, by name, as datastore_list gives it"`
		Namespace     string `json:"namespace"                jsonschema:"the namespace, with those above it: pve/cluster-a"`
		DeleteBackups bool   `json:"delete_backups,omitempty" jsonschema:"remove the backups in it and in every namespace under it; without it a namespace with backups in it is left as it is"`
		Confirm       bool   `json:"confirm,omitempty"        jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	type namespaceDeleteOut struct {
		removal
		RemovedBackups int64 `json:"removed_backups,omitempty" jsonschema:"how many backups went with it"`
		KeptProtected  int64 `json:"kept_protected,omitempty"  jsonschema:"how many protected backups were left, which keep their namespace"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "namespace_delete",
		Description: "Remove a namespace from a datastore, with every namespace under it. One with backups in it is removed only with delete_backups, which removes them too; a protected backup is never removed, and keeps its namespace. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in namespaceDeleteIn) (*mcp.CallToolResult, namespaceDeleteOut, error) {
		ns := strings.Trim(in.Namespace, "/")
		if in.Datastore == "" || ns == "" {
			return nil, namespaceDeleteOut{}, errors.New("datastore and namespace are required: the root of a datastore is not removed this way")
		}
		have, err := r.namespaceNames(ctx, in.Datastore)
		if err != nil {
			return nil, namespaceDeleteOut{}, err
		}
		if !slices.Contains(have, ns) {
			return nil, namespaceDeleteOut{}, fmt.Errorf("%s has no namespace %s: it has %s", in.Datastore, ns, orNothing(strings.Join(slices.DeleteFunc(slices.Clone(have), func(n string) bool { return n == "" }), ", "), "none"))
		}

		out := namespaceDeleteOut{}
		backups := int64(0)
		for _, under := range have {
			if under != ns && !strings.HasPrefix(under, ns+"/") {
				continue
			}
			var groups pbs.GetAdminDatastoreByStoreGroupsResponse
			if groups, err = r.pbs.GetAdminDatastoreByStoreGroups(ctx, in.Datastore, pbs.GetAdminDatastoreByStoreGroupsOptions{Ns: under}); err != nil {
				return nil, namespaceDeleteOut{}, fmt.Errorf("counting the backups in %s: %w", under, err)
			}
			for _, g := range groups.Answer {
				backups += g.BackupCount
			}
			out.goes("the namespace %s", under)
		}
		switch {
		case backups > 0 && !in.DeleteBackups:
			return nil, namespaceDeleteOut{}, fmt.Errorf("%s has %d backups in it and under it: delete_backups removes them with it", ns, backups)
		case backups > 0:
			out.goes("%d backups in it and under it, for good", backups)
		}
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}

		res, err := r.pbs.DeleteAdminDatastoreByStoreNamespace(ctx, in.Datastore, pbs.DeleteAdminDatastoreByStoreNamespaceOptions{Ns: ns, DeleteGroups: new(in.DeleteBackups)})
		if err != nil {
			return nil, namespaceDeleteOut{}, fmt.Errorf("the namespace %s was not removed: %w", ns, err)
		}
		out.done()
		if res.Answer != nil {
			out.RemovedBackups, out.KeptProtected = res.Answer.RemovedSnapshots, res.Answer.ProtectedSnapshots
		}
		if out.KeptProtected > 0 {
			out.Note = fmt.Sprintf("%d protected backups were left, and with them their namespaces", out.KeptProtected)
		}

		return nil, out, nil
	})
}

// namespaceNames are a datastore's namespaces by name, with those above each.
func (r *registry) namespaceNames(ctx context.Context, store string) ([]string, error) {
	all, err := r.namespaces(ctx, store)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, ns := range all {
		out = append(out, ns.Namespace)
	}

	return out, nil
}

// kindNamed is the kind of setting a tool family is named for: datastore for datastore_get and datastore_update.
func (r *registry) kindNamed(tool string) kind {
	for _, k := range r.kinds() {
		if k.tool == tool {
			return k
		}
	}

	panic("there is no kind " + tool)
}

// jobsUsing are the jobs that use a datastore, in words: those that verify or prune it, copy to or from it, or write it to tape.
func (r *registry) jobsUsing(ctx context.Context, store string) ([]string, error) {
	var out []string
	for _, k := range r.kinds() {
		if !slices.Contains([]string{"verify_job", "prune_job", "sync_job", "tape_backup_job"}, k.tool) {
			continue
		}
		rows, err := k.all(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing the %ss: %w", k.noun, err)
		}
		for _, row := range rows {
			local := row["remote"] == nil || row["remote"] == ""
			if row["store"] == store || (local && row["remote-store"] == store) {
				out = append(out, fmt.Sprintf("the %s %s", k.noun, k.keyOf(row)))
			}
		}
	}

	return out, nil
}
