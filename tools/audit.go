package tools

import (
	"cmp"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
)

// Severities of what an audit finds, the gravest first: critical is backups lost or that cannot be restored, warning what will become that if left,
// notice what is worth knowing and harms nothing yet.
const (
	critical = "critical"
	warning  = "warning"
	notice   = "notice"
)

var severities = []string{critical, warning, notice}

// auditFinding is one thing an audit found wrong.
type auditFinding struct {
	Audit     string `json:"audit,omitempty"     jsonschema:"the audit that found it, in audit_all's answer"`
	Severity  string `json:"severity"            jsonschema:"critical: backups are lost or cannot be restored; warning: they will be if left; notice: worth knowing, harming nothing yet"`
	Check     string `json:"check"               jsonschema:"what was found wrong, as one word that by_check counts"`
	Kind      string `json:"kind"                jsonschema:"what it is about: datastore, group, backup, job, task, server"`
	Name      string `json:"name"                jsonschema:"which one, as the tool that describes it takes it: a datastore's or a job's name, a group as vm/100, a task's upid"`
	Datastore string `json:"datastore,omitempty" jsonschema:"the datastore it is in or about"`
	Namespace string `json:"namespace,omitempty" jsonschema:"the namespace it is in"`
	Detail    string `json:"detail"              jsonschema:"the same in a sentence, with what it means and what to look at next"`
}

// auditIn is what every audit takes beside its own limits: how many findings to list, and from where.
type auditIn struct {
	mcpregistry.PageIn
}

// auditOut is what every audit answers: what it found, the gravest first, counted by check, and how much it looked at.
type auditOut struct {
	Findings []auditFinding `json:"findings"`
	ByCheck  map[string]int `json:"by_check" jsonschema:"how many findings there are of each check, on this page or not"`
	Checked  int            `json:"checked"  jsonschema:"how many things the audit looked at: no findings beside nothing checked says there was nothing to look at, not that all is well"`
	mcpregistry.PageOut
}

// findings collects what an audit finds, and answers it paged.
type findings struct {
	all     []auditFinding
	checked int
}

// add notes a finding about something in no namespace.
func (f *findings) add(severity, check, kind, name, store, detail string) {
	f.all = append(f.all, auditFinding{Severity: severity, Check: check, Kind: kind, Name: name, Datastore: store, Detail: detail})
}

// answer is what was found, the gravest first and then by where, one page of it, counted by check.
func (f *findings) answer(in mcpregistry.PageIn) auditOut {
	slices.SortStableFunc(f.all, func(a, b auditFinding) int {
		return cmp.Or(cmp.Compare(slices.Index(severities, a.Severity), slices.Index(severities, b.Severity)), cmp.Compare(a.Datastore, b.Datastore), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Check, b.Check))
	})

	out := auditOut{ByCheck: map[string]int{}, Checked: f.checked}
	for _, found := range f.all {
		out.ByCheck[found.Check]++
	}
	out.Findings, out.PageOut = mcpregistry.Page(f.all, in)

	return out
}

// outcome is how grave a run's ending is, the gravity given for one that failed: none for OK or still running, a notice for warnings, and a warning
// when the server lost track of it, as when it restarted mid-run.
func outcome(status, failed string) string {
	switch {
	case status == "", status == "OK", status == running:
		return ""
	case strings.HasPrefix(status, "WARNINGS"):
		return notice
	case status == "unknown":
		return warning
	default:
		return failed
	}
}

// endedHow is how a run ended, as part of a sentence.
func endedHow(status string) string {
	switch {
	case strings.HasPrefix(status, "WARNINGS"):
		return "ended with warnings (" + status + ")"
	case status == "unknown":
		return "was lost track of, as when the server restarts while it runs"
	default:
		return "failed: " + status
	}
}
