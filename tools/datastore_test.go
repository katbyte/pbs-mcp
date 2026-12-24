package tools

import (
	"slices"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// datastore_list joins each datastore with its space, by name: how full each is and when it will be full, what its maintenance is and why, and why
// its space cannot be read.
func TestDatastoreListSaysHowFullEachIsAndWhetherItCanBeUsed(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /admin/datastore", datastoresAnswer)
	srv.Answer("GET /status/datastore-usage", usageAnswer)
	rows := acctest.Rows(t, session(t, srv, Options{}).Call(t, "datastore_list", nil)["datastores"], "datastores")

	names := make([]string, 0, len(rows))
	byName := map[string]map[string]any{}
	for _, row := range rows {
		names = append(names, acctest.Str(row["name"]))
		byName[acctest.Str(row["name"])] = row
	}
	if want := []string{"archive", "backups", "parked", "spare"}; !slices.Equal(names, want) {
		t.Fatalf("datastores = %v, want %v by name", names, want)
	}

	backups := byName["backups"]
	if acctest.Num(t, backups["used_percent"], "used_percent") != 95 || acctest.Decimal(t, backups["available_bytes"], "available_bytes") != 5254258688 || backups["estimated_full"] != "2099-01-01T03:00:00Z" || backups["comment"] != "every guest" {
		t.Errorf("backups = %v", backups)
	}
	// a date that has passed is the server's way of saying it is not filling
	if byName["archive"]["estimated_full"] != nil || byName["spare"]["estimated_full"] != nil {
		t.Errorf("a datastore that is not filling has a date: %v, %v", byName["archive"], byName["spare"])
	}
	if spare := byName["spare"]; spare["maintenance"] != "read-only" || spare["maintenance_message"] != "moving disks" {
		t.Errorf("spare = %v", spare)
	}
	if parked := byName["parked"]; parked["maintenance"] != "offline" || acctest.Str(parked["error"]) == "" || acctest.NumOr0(parked["total_bytes"]) != 0 {
		t.Errorf("parked = %v", parked)
	}
}
