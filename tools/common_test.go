package tools

import (
	"testing"
)

// A time is taken as an answer gives one, or as the server does, and anything else is refused with the form to give it in.
func TestParseTimeTakesWhatTheAnswersGive(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]int64{"2026-12-19T22:44:02Z": 1797720242, "2026-12-19T23:44:02+01:00": 1797720242, "1797720242": 1797720242} {
		if got, err := parseTime("backup_time", in); err != nil || got != want {
			t.Errorf("parseTime(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"yesterday", "17977e3", "2026-12-19", ""} {
		if _, err := parseTime("backup_time", in); err == nil {
			t.Errorf("parseTime(%q) was taken", in)
		}
	}
}

// A datastore's maintenance is read as the server writes it, its type alone or with a message, in either order.
func TestMaintenanceReadsTheWayTheServerWritesIt(t *testing.T) {
	t.Parallel()

	for in, want := range map[string][2]string{
		"":                               {"", ""},
		"offline":                        {"offline", ""},
		"read-only,message=moving disks": {"read-only", "moving disks"},
		"type=offline,message=new disks": {"offline", "new disks"},
		"message=later,type=read-only":   {"read-only", "later"},
	} {
		if kind, message := maintenance(in); kind != want[0] || message != want[1] {
			t.Errorf("maintenance(%q) = %q, %q; want %q, %q", in, kind, message, want[0], want[1])
		}
	}
}

// What a task was about is read from its worker_id, which each kind writes its own way.
func TestTaskOfReadsWhatATaskWasAbout(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind, workerID, store, backupType, backupID string
	}{
		{"backup", "backups:vm/100", "backups", "vm", "100"},
		{"reader", "archive:host/fileserver", "archive", "host", "fileserver"},
		{"verify_snapshot", "backups:ct/200/6B2708B2", "backups", "ct", "200"},
		{"verificationjob", "backups:verify-lab", "backups", "", ""},
		{"prunejob", "backups", "backups", "", ""},
		{"syncjob", "offsite:backups:archive::copy-offsite", "archive", "", ""},
		{"syncjob", "-:backups:archive::copy-to-archive", "archive", "", ""},
		{"logrotate", "", "", "", ""},
	} {
		got := taskOf("", "localhost", c.kind, c.workerID, "root@pam", "OK", 1, 2)
		if got.Datastore != c.store || got.BackupType != c.backupType || got.BackupID != c.backupID {
			t.Errorf("%s %s read as %q %q %q", c.kind, c.workerID, got.Datastore, got.BackupType, got.BackupID)
		}
	}
}

// Guests are ordered by number and hosts by name after them.
func TestCompareIDsOrdersGuestsByNumber(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		a, b string
		want int
	}{{"99", "100", -1}, {"100", "99", 1}, {"100", "101", -1}, {"100", "fileserver", -1}, {"alpha", "beta", -1}, {"7", "7", 0}} {
		if got := compareIDs(c.a, c.b); got != c.want {
			t.Errorf("compareIDs(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// Where a job reaches, what a prune keeps, and how a run ended are said in words.
func TestJobsAreSaidInWords(t *testing.T) {
	t.Parallel()

	zero, two := int64(0), int64(2)
	for _, c := range []struct{ got, want string }{
		{reach("backups", "", nil), "backups and every namespace under it"},
		{reach("backups", "lab", &zero), "backups, namespace lab alone"},
		{reach("backups", "lab", &two), "backups, namespace lab and 2 levels of namespaces under it"},
		{keep{}.String(), "it has no rules, so it keeps every backup"},
		{keep{Last: 3, Weekly: 4, Yearly: 1}.String(), "it keeps last 3, weekly 4, yearly 1"},
		{endedHow("WARNINGS: 2"), "ended with warnings (WARNINGS: 2)"},
		{endedHow("unknown"), "was lost track of, as when the server restarts while it runs"},
		{endedHow("client error (Connect)"), "failed: client error (Connect)"},
		{sized(512), "512 B"},
		{sized(1536), "1.5 KiB"},
		{sized(5254258688), "4.9 GiB"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}

	for status, want := range map[string]string{"": "", "OK": "", running: "", "WARNINGS: 1": notice, "unknown": warning, "it broke": critical} {
		if got := outcome(status, critical); got != want {
			t.Errorf("outcome(%q) = %q, want %q", status, got, want)
		}
	}
	if last := lastRunOf("daily", 0, "", 0, verifyUPID); last.LastRunStatus != running || last.LastRunOK {
		t.Errorf("a run with no end = %+v, want running", last)
	}
}
