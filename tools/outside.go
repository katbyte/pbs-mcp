package tools

// answerLength is the most of any one piece of text an answer carries: what came from the server is cleaned of what does not show and cut to this.
const answerLength = 16 << 10

// handles are the answer fields, by JSON name, that a later call hands back or a person types in: a datastore, a group, a job, a task. They go back
// exactly as they came, so the registry leaves them uncleaned.
var handles = []string{"upid", "datastore", "namespace", "backup_type", "backup_id", "backup_time", "id", "name", "worker_id", "user", "owner", "remote", "remote_store", "remote_namespace", "host", "auth_id", "fingerprint", "type", "group_filter", "last_run_upid", "verify_upid", "direction", "path", "token", "who", "role", "secret", "secret_file"}

// serverSaid are the answer fields that carry the server's own words: what went wrong, and a task's log. Such words can quote an address with a
// password in it, which was never the caller's to see, so an address under one of these names loses its sign-in, its query and what follows a #.
var serverSaid = []string{"status", "last_run_status", "error", "lines", "last_lines", "detail", "note"}
