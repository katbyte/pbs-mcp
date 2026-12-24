// Package tools defines the MCP tools pbs-mcp serves, split by what they act on (server.go, ...). Tools are named resource first (server_*,
// datastore_*, task_*, backup_*, audit_*) so they group by what they act on.
//
// Every tool is registered through add with a kind: read tools never change what the server holds, write tools do and are only registered with
// --enable-write, and delete tools remove what cannot be put back and are only registered with --enable-delete as well. --ask beside them has each
// call of what they register wait for the person at the client to say yes. A session reads until it is told it may do more: a backup server holds the
// only other copy of everything, and a wrong change loses it. --toolsets picks the groups a session needs, and --allow-tools and --deny-tools narrow
// them further.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options controls which tools are registered.
type Options struct {
	// EnableWrite registers the tools that change something. Off unless the operator opts in: with nothing said, a session can only read.
	EnableWrite bool
	// EnableDelete registers the tools that delete. A delete is a change, so it needs EnableWrite too, and is refused without it rather than quietly
	// registering nothing.
	EnableDelete bool
	// Ask has each call of a write or delete tool wait for the person at the client to say yes. It registers none, so it needs EnableWrite; a client
	// that cannot ask its user is refused the call.
	Ask bool
	// Toolsets, when set, limits registration to the named groups (see Toolsets). Core is always included, so a set can be asked for on its own.
	// Allow adds to them and Deny takes away.
	Toolsets []string
	// Allow asks for tools by name: exact names, a pattern with one "*" at either end (task_*, *_list), or the essential preset. Beside Toolsets it
	// adds to them; on its own it is only the tools it names. It lets nothing past EnableWrite or EnableDelete.
	Allow []string
	// Deny takes matching tools out of whatever Toolsets and Allow asked for: it is how a toolset is narrowed.
	Deny []string
}

// Toolsets group the tools by the job someone is doing, so a client loads the part it needs and not all of them: every tool's definition is spent
// from a client's context before anyone asks a question.
//
// "all" is every tool, which is what the package registers when no toolset is asked for; the binary defaults to core and audit instead (see
// cli.DefaultToolsets). --toolsets also takes a resource family, every tool with that prefix ("task" for task_*), read off the tools themselves.
//
// Every tool belongs to exactly one set (TestEveryToolIsInExactlyOneToolset proves it), and core comes along with whatever else is asked for.
var Toolsets = withKinds(map[string][]string{
	// enough to know which server this is, where it keeps backups and what it has been doing: the base every other set assumes
	mcpregistry.Core: {
		"server_info", "datastore_list", "task_list", "task_get", "task_log",
	},
	// find what is wrong: each audit only reports, and changes nothing
	"audit": {
		"audit_all", "audit_space", "audit_jobs", "audit_backups", "audit_tasks",
	},
	// the backups themselves: where they are, what each holds, and keeping or removing one
	"backups": {
		"namespace_list", "namespace_create", "namespace_move", "namespace_delete",
		"backup_group_list", "backup_group_update", "backup_group_delete", "backup_notes_get", "backup_notes_set",
		"backup_snapshot_list", "backup_snapshot_files", "backup_snapshot_protect", "backup_snapshot_delete", "backup_prune", "backup_verify",
	},
	// where backups are kept: making, changing and removing a datastore, and the object stores one can keep its data in
	"datastores": {
		"datastore_create", "datastore_delete",
	},
	// who may use the server and what each may do: users, API tokens, the roles the acl grants them, and the realms they sign in from
	"access": {
		"token_list", "token_create", "token_update", "token_delete", "backup_token_create",
		"acl_list", "acl_grant", "acl_revoke", "role_list", "permission_list", "tfa_list", "user_unlock",
	},
	// where the server sends word of a finished job or a problem, and which notifications go where
	"notifications": {"notification_target_test"},
	// the server itself: its settings, logs, report and load, its network, disks and services, its packages, certificate and subscription
	"system": {
		"server_log", "server_access_log", "server_report", "server_stats", "network_list", "disk_list", "service_list", "service_control",
		"apt_list", "apt_refresh", "apt_repository_list", "apt_repository_add", "apt_repository_set",
		"certificate_list", "certificate_upload", "certificate_delete", "subscription_set", "subscription_delete",
	},
	// tape: media pools and the jobs that write backups to tape
	"tape": {
		"tape_drive_list", "tape_media_list", "tape_media_content", "tape_drive_control", "tape_label", "tape_format", "tape_backup", "tape_backup_job_run", "tape_restore",
		"tape_media_update", "tape_media_delete", "tape_key_list", "tape_key_create", "tape_key_update", "tape_key_restore", "tape_key_delete",
	},
	// what the server does on a schedule, and doing it now: clearing out unused data, checking backups, pruning old ones and copying them
	"jobs": {
		"gc_job_list", "verify_job_list", "prune_job_list", "sync_job_list", "remote_list",
		"gc_run", "verify_job_run", "prune_job_run", "sync_job_run", "datastore_sync", "task_stop",
		"encryption_key_list", "encryption_key_create", "encryption_key_archive", "encryption_key_delete",
	},
})

// ToolsetOrder is the order a listing shows the sets in: the base first.
var ToolsetOrder = []string{mcpregistry.Core, "audit", "backups", "datastores", "jobs", "access", "notifications", "system", "tape"}

// withKinds is the toolsets with every kind's tools added to its set.
func withKinds(sets map[string][]string) map[string][]string {
	kinds, _ := kindTools()
	for set, tools := range kinds {
		sets[set] = append(sets[set], tools...)
	}

	return sets
}

// EssentialTools is the preset --allow-tools essential asks for: enough to know which server this is, what it holds and what is wrong with it.
var EssentialTools = []string{
	"server_info", "datastore_list", "task_list", "audit_all",
}

// The kinds a tool is added with, in go-kt's registry's terms: a read tool never changes what the server holds, a write tool does, and a delete tool
// removes what cannot be put back.
const (
	readTool   = mcpregistry.Read
	writeTool  = mcpregistry.Write
	deleteTool = mcpregistry.Delete
)

// registry is this application's tools and what they share. Which of them a session gets, and what each tells a client about itself, is go-kt's
// registry's work, so the allow and deny patterns are checked against every tool before any is registered.
type registry struct {
	// pbs is the client for the one server this process works on
	pbs  *pbs.Client
	opts Options
	// tools holds every tool queued, made when the first is (see queued)
	tools *mcpregistry.Registry
	// errorLog is where a handler's panic is logged; nil is the process's log
	errorLog func(format string, args ...any)
	// beforeAsk is beforeAsk in a registry of every tool; a test's registry of a few has none, as go-kt refuses one naming a tool it lacks
	beforeAsk map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error)
}

// toolHints are what a write tool tells a client about itself beyond its kind: additive when it only ever adds, idempotent when calling it again
// with the same arguments changes nothing more. Every write tool has an entry, decided on its own; one missing is marked destructive, and fails
// TestEveryWriteToolIsHinted. Risk is what is at stake, told to the person --ask asks, where go-kt's own line would say too little or too much; it
// shares the question's first line with the server and the tool, so it is short.
var toolHints = withKindHints(map[string]mcpregistry.Hints{
	// a verify only reads, and marks each backup as found good or bad
	"verify_job_run": {Additive: true, Risk: "It only reads backups, and marks them sound or not."},
	// clearing out frees the space of data no backup uses any more, which is then gone; pruning removes backups the job's rules no longer keep; a
	// copy can remove what vanished from where it copies from
	"gc_run":        {Risk: "It removes only data no backup uses."},
	"prune_job_run": {Risk: "The backups it removes cannot be got back."},
	"sync_job_run":  {},
	// a stopped task stays stopped, and what it was doing is left undone: a backup stopped is no backup
	"task_stop": {Idempotent: true, Risk: "What it was doing is left undone."},
	// protecting a backup keeps it from every prune; unprotecting one lets the next prune take it
	"backup_snapshot_protect": {Idempotent: true},
	// a new datastore, namespace or token is only added; a second call is refused, as the first made it
	"datastore_create":    {Additive: true},
	"namespace_create":    {Additive: true},
	"token_create":        {Additive: true},
	"backup_token_create": {Additive: true},
	// a token's new secret shuts out the old one, so it is never the same twice
	"token_update": {},
	// a role granted again changes nothing; one taken away again neither
	"acl_grant":  {Additive: true, Idempotent: true},
	"acl_revoke": {Idempotent: true},
	// a group given the owner it has, or notes it has, changes nothing; a verify only marks each backup sound or failed
	"backup_group_update": {Idempotent: true},
	"backup_notes_set":    {Idempotent: true},
	"backup_verify":       {Additive: true, Risk: "It only reads backups, and marks them sound or not."},
	"datastore_sync":      {}, // says more for each call (beforeAsk)
	"namespace_move":      {},
	// a repository set up or set again changes nothing more; a refresh only fetches lists; a certificate given replaces the one there was
	"apt_repository_add": {Additive: true, Idempotent: true},
	"apt_repository_set": {Idempotent: true},
	"apt_refresh":        {Idempotent: true, SendsOut: true, Risk: "It only fetches package lists."},
	"service_control":    {Risk: "A stop or restart cuts off the backups under way."},
	"certificate_upload": {Risk: "Each client that checks the server's fingerprint needs the new one."},
	"subscription_set":   {Idempotent: true, SendsOut: true},
	// a test notification goes out each time; a lock lifted stays lifted; a key archived or brought back stays so
	"notification_target_test": {SendsOut: true, Risk: "It only sends a test message."},
	"user_unlock":              {Idempotent: true},
	"encryption_key_create":    {Additive: true},
	"encryption_key_archive":   {Idempotent: true},
	// what is read back from tape is added to what was there; a tape's marks and a key's password stay as set; a backup to tape, by hand or by a job,
	// may write over a tape whose media set is past its pool's retention
	"tape_drive_control":  {},
	"tape_label":          {Additive: true},
	"tape_backup":         {Risk: "It may write over a tape whose retention has run out."},
	"tape_backup_job_run": {Risk: "It may write over a tape whose retention has run out."},
	"tape_restore":        {Additive: true},
	"tape_media_update":   {Idempotent: true},
	"tape_key_create":     {Additive: true},
	"tape_key_update":     {Idempotent: true},
	"tape_key_restore":    {Additive: true, Idempotent: true},

	// what is at stake in a delete, where it is more or less than go-kt's "It deletes."; one that removes only settings, which can be made again, is
	// left to that
	"backup_group_delete":    {Risk: "Its backups cannot be got back."},
	"backup_snapshot_delete": {Risk: "What it held can no longer be restored."},
	"backup_prune":           {Risk: "The backups it removes cannot be got back."},
	// namespace_delete and datastore_delete say more for each call (beforeAsk)
	"namespace_delete":      {Risk: "With delete_backups, its backups go too, for good."},
	"datastore_delete":      {Risk: "With destroy_data, its backups go too, for good."},
	"encryption_key_delete": {Risk: "What it encrypted then needs a copy kept elsewhere."},
	"tape_key_delete":       {Risk: "Its tapes can then be read only with its password."},
	"token_delete":          {Risk: "It cannot be undone: a new token gets a new secret."},
	"certificate_delete":    {Risk: "Each client that checks the server's fingerprint needs the new one."},
	"subscription_delete":   {Risk: "It can be given back with subscription_set."},
	"tape_format":           {Risk: "What was on the tape cannot be got back."},
	"tape_media_delete":     {Risk: "Nothing on the tape changes, so it can be read in again."},
})

// beforeAsk are the tools whose risk lies in how they are called, each telling what is at stake in the one call the person is asked about.
var beforeAsk = map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error){
	"namespace_delete": riskOf(func(args map[string]any) string {
		if on(args, "delete_backups") {
			return "Its backups, and those under it, go too, for good."
		}

		return "It stays if any backup is in it or under it."
	}),
	"datastore_delete": riskOf(func(args map[string]any) string {
		if on(args, "destroy_data") {
			return "Its backups go too, for good."
		}

		return "Its backups stay on its disk, and can be taken back."
	}),
	"backup_snapshot_protect": riskOf(func(args map[string]any) string {
		if on(args, "protected") {
			return "It only keeps the backup from being removed."
		}

		return "The next prune may then remove it."
	}),
	"datastore_sync": riskOf(func(args map[string]any) string {
		if on(args, "remove_vanished") {
			return "Backups the source no longer has go from the copy, for good."
		}

		return "It only adds to the copy."
	}),
	"service_control": riskOf(func(args map[string]any) string {
		if args["action"] == "start" {
			return "It only starts the service."
		}

		return ""
	}),
}

// shownArguments are the arguments named like a credential that hold only a file's path, so the person asked sees where a secret is kept
// (TestEveryShownArgumentIsAFilesPath).
var shownArguments = map[string][]string{
	"token_create": {"secret_file"}, "token_update": {"secret_file"}, "backup_token_create": {"secret_file"}, "encryption_key_create": {"secret_file"},
	"tape_key_create": {"password_file"}, "tape_key_restore": {"password_file"}, "tape_key_update": {"password_file", "new_password_file"},
}

// riskOf is a BeforeAsk that tells what is at stake in one call by its arguments, which go-kt has checked are ones the tool takes; an empty answer
// keeps the tool's own line.
func riskOf(risk func(args map[string]any) string) func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	return func(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
		var in map[string]any
		if err := json.Unmarshal(call.Arguments, &in); err == nil {
			if said := risk(in); said != "" {
				call.Risk = said
			}
		}

		return call, nil
	}
}

// on is whether a call was given the argument as true.
func on(args map[string]any, name string) bool {
	given, ok := args[name].(bool)

	return ok && given
}

// withKindHints is the hints with every kind's added.
func withKindHints(hints map[string]mcpregistry.Hints) map[string]mcpregistry.Hints {
	_, kinds := kindTools()
	maps.Copy(hints, kinds)

	return hints
}

// queued is every tool queued so far, in go-kt's registry, which is made when the first tool is.
func (r *registry) queued() *mcpregistry.Registry {
	if r.tools == nil {
		r.tools = mcpregistry.New(mcpregistry.Config{
			Toolsets:       Toolsets,
			Essential:      EssentialTools,
			Hints:          toolHints,
			LogError:       r.errorLog,
			CleanAnswers:   answerLength,
			LeaveAsIs:      handles,
			BlankAddresses: serverSaid,
			// a call that only says what it would do changes nothing, so --ask does not put it to the person
			// (TestADryRunOrAMissingConfirmChangesNothing)
			DryRun:         "dry_run",
			Confirm:        "confirm",
			BeforeAsk:      r.beforeAsk,
			ShownArguments: shownArguments,
			// a tool's schemas are built when it is first called, as most of what an idle server holds is them; the server is made with
			// server.FixedTools, and the tests build every one
			SchemasOnFirstCall: true,
		})
	}

	return r.tools
}

// add queues a typed tool. go-kt's registry sets its annotations from its kind and hints, turns a panic into an error, and sends an empty list as []
// rather than null, which a client would read as "not fetched".
func add[In, Out any](r *registry, kind mcpregistry.Kind, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	mcpregistry.Add(r.queued(), kind, t, h)
}

// queueTools queues every tool there is; which of them a session gets is decided after.
func queueTools(r *registry) {
	registerServerTools(r)
	registerDatastoreTools(r)
	registerTaskTools(r)
	registerTaskChanges(r)
	registerBackupTools(r)
	registerBackupChanges(r)
	registerJobTools(r)
	registerJobChanges(r)
	registerConfigTools(r)
	registerDatastoreChanges(r)
	registerAccessTools(r)
	registerBackupUpkeep(r)
	registerSystemTools(r)
	registerKeyTools(r)
	registerNotifyTools(r)
	registerTapeTools(r)
	registerSpaceAudit(r)
	registerJobAudit(r)
	registerBackupAudit(r)
	registerTaskAudit(r)
	registerAllAudit(r)
}

// check refuses options that contradict each other.
func (o *Options) check() error {
	switch {
	case o.Ask && !o.EnableWrite:
		return errors.New("--ask needs --enable-write (PBS_ENABLE_WRITE=true) beside it: it asks before each change, and only reads are registered without that; add --enable-delete too for deletes")
	case o.EnableDelete && !o.EnableWrite:
		return errors.New("--enable-delete needs --enable-write (PBS_ENABLE_WRITE=true) beside it: a delete is a change, and no change is made without that")
	}

	return nil
}

// selection is the options in go-kt's registry's terms.
func (o *Options) selection() mcpregistry.Selection {
	return mcpregistry.Selection{
		ReadOnly:     !o.EnableWrite,
		EnableDelete: o.EnableDelete,
		Ask:          o.Ask,
		Toolsets:     o.Toolsets,
		Allow:        o.Allow,
		Deny:         o.Deny,
	}
}

// RegisterAll adds every tool the options permit to the MCP server and returns the names registered. A toolset or pattern that names no tool is
// refused, so a typo cannot quietly hide one. The server is not called: one that is down is something the tools report, not a reason to have none.
func RegisterAll(server *mcp.Server, c *pbs.Client, opts Options) ([]string, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}
	if c == nil {
		return nil, errors.New("no client for a Proxmox Backup Server was given")
	}
	r := &registry{pbs: c, opts: opts, beforeAsk: beforeAsk}
	queueTools(r)

	return r.queued().Register(server, opts.selection())
}

// ToolInfo describes a tool the options would register.
type ToolInfo = mcpregistry.Info

// described is every tool queued with no server behind it, for the answers that need none: registering a tool never calls the server, only calling
// it does. The client is an empty one, as the tools hold its methods.
func described(opts Options) *mcpregistry.Registry {
	r := &registry{pbs: &pbs.Client{}, opts: opts, beforeAsk: beforeAsk}
	queueTools(r)

	return r.queued()
}

// Describe lists the tools the options would register, for `pbs-mcp tools`. It needs no server, and makes the same choice RegisterAll does.
func Describe(opts Options) ([]ToolInfo, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}

	return described(opts).Describe(opts.selection())
}

// ToolsetNames lists the curated toolsets, for help output.
func ToolsetNames() []string {
	return mcpregistry.New(mcpregistry.Config{Toolsets: Toolsets}).ToolsetNames()
}

// FamilyNames lists the resource prefixes --toolsets takes, for help output.
func FamilyNames() []string {
	return described(Options{}).FamilyNames()
}
