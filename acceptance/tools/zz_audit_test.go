//go:build acceptance

package tools_test

import (
	"slices"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// findings is what an audit found, as check@name.
func findings(t *testing.T, tool string) []string {
	t.Helper()

	rows := acctest.Rows(t, suite.Call(t, tool, map[string]any{"limit": 1000})["findings"], "findings")
	found := make([]string, 0, len(rows))
	for _, f := range rows {
		found = append(found, acctest.Str(f["check"])+"@"+acctest.Str(f["name"]))
	}

	return found
}

// The audits find what furnish.sh broke on purpose. They run last, after the tests that change things, which leave what is broken as it was.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestTheAuditsFindWhatIsWrong(t *testing.T) {
	live(t)

	for tool, want := range map[string][]string{
		"audit_space":   {"datastore_in_maintenance@" + testenv.Spare, "datastore_in_maintenance@" + testenv.Parked},
		"audit_jobs":    {"verify_failed@" + testenv.VerifyAll, "sync_failed@" + testenv.CopyOffsite, "prune_off@" + testenv.PruneArchive, "datastore_unverified@" + testenv.Archive},
		"audit_backups": {"newest_backup_damaged@vm/101", "backup_stale@vm/300"},
	} {
		got := findings(t, tool)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("%s found %v, want %s among them", tool, got, w)
			}
		}
	}

	// the cut-off backup of vm/102 has no later try that worked
	var cutOff bool
	for _, f := range acctest.Rows(t, suite.Call(t, "audit_tasks", map[string]any{"days": 3650, "limit": 1000})["findings"], "findings") {
		cutOff = cutOff || (f["check"] == "backup_failed" && f["severity"] == "critical" && f["datastore"] == testenv.Backups)
	}
	if !cutOff {
		t.Error("audit_tasks did not find the backup cut off partway")
	}

	all := suite.Call(t, "audit_all", nil)
	if acctest.Num(t, all["critical"], "critical") == 0 || len(acctest.Rows(t, all["audits"], "audits")) != 4 {
		t.Errorf("audit_all = %v", all)
	}
}
