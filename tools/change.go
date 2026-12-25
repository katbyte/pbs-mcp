package tools

import (
	"fmt"
	"strings"
)

// What every write and delete answers beside the thing it changed. A write takes dry_run and says what it would do; a delete does nothing without
// confirm and says what would go.

// changed is what a write answers of what it did, or of what it would do on a dry run.
type changed struct {
	Changes []string `json:"changes"           jsonschema:"what was done, in words; empty when nothing needed doing"`
	DryRun  bool     `json:"dry_run,omitempty" jsonschema:"nothing was done: changes says what would be"`
	Note    string   `json:"note,omitempty"    jsonschema:"anything more the change needs said, such as how to follow it"`
}

// did notes one change, said as it would be on a dry run or as it was done otherwise.
func (c *changed) did(would, done string, args ...any) {
	said := done
	if c.DryRun {
		said = would
	}

	c.Changes = append(c.Changes, fmt.Sprintf(said, args...))
}

// noted adds to the note.
func (c *changed) noted(format string, args ...any) {
	c.Note = joined(c.Note, fmt.Sprintf(format, args...))
}

// removal is what a delete answers: what it would take away, and whether it did.
type removal struct {
	WouldGo []string `json:"would_go,omitempty" jsonschema:"what removing it takes away; absent once it is removed"`
	Removed bool     `json:"removed"            jsonschema:"whether it was removed: without confirm nothing is"`
	Note    string   `json:"note,omitempty"     jsonschema:"anything more the removal needs said, such as what confirm does"`
}

// goes notes something the delete would take away.
func (r *removal) goes(format string, args ...any) {
	r.WouldGo = append(r.WouldGo, fmt.Sprintf(format, args...))
}

// done marks the delete made: what would go has gone.
func (r *removal) done() {
	r.Removed, r.WouldGo = true, nil
}

// joined is two notes as one.
func joined(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}

	return strings.TrimSuffix(a, ".") + ". " + b
}

// sized is a number of bytes as a person reads it: 512 B, 1.5 GiB.
func sized(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
