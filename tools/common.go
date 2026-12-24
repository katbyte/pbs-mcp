package tools

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// Instructions are what a client is told on connecting, after what go-kt says of every server: the rules that hold between these tools, said once so
// that no tool's description has to.
var Instructions = []string{
	"Every list takes limit (100 unless given, 1000 at most) and offset, and answers total, offset and, while there is another page, the next_offset to pass back as offset.",
	"A datastore is named by its name. A backup group is its backup_type (vm, ct or host) and backup_id (a guest's number, or a host's name) within a namespace, the datastore's top level when none is given; a backup is its group and its backup_time. A task is named by its upid.",
	"Sizes are in bytes and times in RFC 3339, in UTC. A run's status is OK, WARNINGS: n, unknown when the server lost track of it, or the error itself; ok is true only for OK.",
	"The API token sees no more than its user: a list that is short or empty may be a token without the role to see it, which server_info says.",
}

// when is a moment as an answer gives one, RFC 3339 in UTC, or "" for none.
func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}

// unix is a time as the server gives one, seconds since 1970, as an answer gives one: "" for none, which the server writes as 0 or leaves out.
func unix(seconds int) string {
	if seconds <= 0 {
		return ""
	}

	return when(time.Unix(int64(seconds), 0))
}

// parseTime reads a time as a caller gives one, RFC 3339 or seconds since 1970, into seconds since 1970 as the server takes it.
func parseTime(name, value string) (int, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return int(t.Unix()), nil
	}

	var seconds int
	if _, err := fmt.Sscanf(value, "%d", &seconds); err == nil && strconv.Itoa(seconds) == value {
		return seconds, nil
	}

	return 0, fmt.Errorf("%s %q is not a time: give it in RFC 3339, as the answers do (2026-12-22T06:50:21Z)", name, value)
}

// ok says whether a run ended well: OK alone, not with warnings, not unknown and not an error.
func ok(status string) bool { return status == "OK" }

// orNothing is a text, or what to say when it is empty.
func orNothing(text, otherwise string) string {
	if strings.TrimSpace(text) == "" {
		return otherwise
	}

	return text
}

// percent is how much of a whole a part is, in hundredths, rounded down: 0 for a whole of nothing.
func percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}

	return int(int64(part) * 100 / int64(whole))
}

// maintenance is a datastore's maintenance as the server writes it, "read-only,message=moving disks" or "offline", as its type and its message.
func maintenance(mode string) (kind, message string) {
	for part := range strings.SplitSeq(mode, ",") {
		key, value, named := strings.Cut(part, "=")
		switch {
		case !named && kind == "":
			kind = key
		case key == "type":
			kind = value
		case key == "message":
			message = value
		}
	}

	return kind, message
}

// group is a backup group as a person writes one: vm/100.
func group(backupType, backupID string) string { return backupType + "/" + backupID }

// inNamespace is where something is, as part of a sentence: a datastore, and the namespace in it when there is one.
func inNamespace(store, ns string) string {
	if ns == "" {
		return store
	}

	return store + ", namespace " + ns
}

// node is the name every call under nodes/ is made on.
const node = pbs.Node
