//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/tools"
)

// The server's own upkeep through the tools: its logs, report, load, network, disks and services read; its package lists fetched and a repository
// set up and turned off; its certificate given back to it, so its fingerprint stays; and a subscription key given and taken away.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestTheServerIsLookedAfter(t *testing.T) {
	live(t)
	ctx := t.Context()

	// what it says of itself
	suite.Call(t, "server_log", map[string]any{"limit": 20})
	if report := acctest.Strs(t, suite.Call(t, "server_report", nil)["lines"], "lines"); len(report) < 20 || !strings.Contains(strings.Join(report, "\n"), "proxmox-backup") {
		t.Errorf("the report = %d lines", len(report))
	}
	suite.Call(t, "server_stats", map[string]any{"timeframe": "hour", "peak": true})
	if msg := suite.CallErr(t, "server_stats", map[string]any{"timeframe": "century"}); !strings.Contains(msg, "hour, day, week") {
		t.Errorf("a timeframe there is not = %q", msg)
	}
	if _, ok := rows(t, suite, "network_list", nil, "interfaces", "name")["eth0"]; !ok {
		t.Error("network_list has no eth0")
	}
	suite.Call(t, "disk_list", nil)
	suite.Call(t, "service_list", nil)

	// who asked for what, a refusal among them
	reader := asReader(t, tools.Options{EnableWrite: true})
	reader.CallErr(t, "namespace_create", map[string]any{"datastore": "backups", "namespace": "tools-refused"})
	refused := acctest.Rows(t, suite.Call(t, "server_access_log", map[string]any{"who": "audit@pbs", "min_status": 400, "limit": 20})["requests"], "requests")
	if len(refused) == 0 || acctest.NumOr0(refused[0]["status"]) != 403 || !strings.Contains(acctest.Str(refused[0]["path"]), "/namespace") {
		t.Errorf("the reader's refusals = %v", refused)
	}

	// a service: in the test server's container there is no systemd to do it, which the answer says
	if dry := suite.Call(t, "service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "reload", "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	if msg := suite.CallErr(t, "service_control", map[string]any{"service": "proxmox-backup-proxy", "action": "reload", "wait": 300}); !strings.Contains(msg, "systemctl") {
		t.Errorf("reloading with no systemd = %q", msg)
	}

	// packages, and where they come from
	versions := rows(t, suite, "apt_list", nil, "packages", "package")
	if versions["proxmox-backup-server"] == nil {
		t.Errorf("apt_list has no proxmox-backup-server: %v", versions)
	}
	if refreshed := suite.Call(t, "apt_refresh", map[string]any{"wait": 600}); acctest.Object(t, refreshed["task"], "task")["status"] == "running" {
		t.Errorf("apt_refresh = %v", refreshed)
	}
	suite.Call(t, "apt_list", map[string]any{"updates": true})
	repos := suite.Call(t, "apt_repository_list", nil)
	standard := map[string]map[string]any{}
	for _, s := range acctest.Rows(t, repos["standard"], "standard") {
		standard[acctest.Str(s["handle"])] = s
	}
	if standard["test"] == nil {
		t.Fatalf("the standard repositories = %v", standard)
	}
	// a server set up by an earlier run has the test repository already: it is turned off first, so the add has something to do
	testRepo := func() map[string]any {
		for _, rp := range acctest.Rows(t, suite.Call(t, "apt_repository_list", map[string]any{"limit": 1000})["repositories"], "repositories") {
			if strings.Contains(strings.Join(acctest.Strs(t, rp["components"], "components"), " "), "pbs-test") {
				return rp
			}
		}

		return nil
	}
	if rp := testRepo(); rp != nil && acctest.BoolOf(rp["enabled"]) {
		suite.Call(t, "apt_repository_set", map[string]any{"file": rp["file"], "index": rp["index"], "enabled": false})
	}
	if dry := suite.Call(t, "apt_repository_add", map[string]any{"handle": "test", "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	suite.Call(t, "apt_repository_add", map[string]any{"handle": "test"})
	added := testRepo()
	if added == nil || !acctest.BoolOf(added["enabled"]) {
		t.Fatalf("the test repository = %v", added)
	}
	off := map[string]any{"file": added["file"], "index": added["index"], "enabled": false}
	suite.Call(t, "apt_repository_set", off)
	if again := suite.Call(t, "apt_repository_set", off); len(acctest.Strs(t, again["changes"], "changes")) != 0 {
		t.Errorf("turning off what is off = %v", again)
	}
	if msg := suite.CallErr(t, "apt_repository_add", map[string]any{"handle": "nightly"}); !strings.Contains(msg, "no-subscription") {
		t.Errorf("a handle there is not = %q", msg)
	}

	// its certificate, given back to it: the fingerprint stays, so every client still trusts it
	certs := rows(t, suite, "certificate_list", nil, "certificates", "file")
	// the fingerprint in capitals, as the server's own pages give it
	if upper := strings.ToUpper(world.Fingerprint); certs["proxy.pem"]["fingerprint"] != upper {
		t.Fatalf("certificate_list = %v, want the fingerprint %s", certs["proxy.pem"], strings.ToUpper(world.Fingerprint))
	}
	pem, err := world.Exec(ctx, "cat", "/etc/proxmox-backup/proxy.pem")
	if err != nil {
		t.Fatal(err)
	}
	key, err := world.Exec(ctx, "cat", "/etc/proxmox-backup/proxy.key")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "proxy.key")
	if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	if dry := suite.Call(t, "certificate_upload", map[string]any{"certificates": pem, "key_file": keyFile, "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	uploaded := suite.Call(t, "certificate_upload", map[string]any{"certificates": pem, "key_file": keyFile})
	if !strings.Contains(acctest.Str(uploaded["note"]), strings.ToUpper(world.Fingerprint)) {
		t.Errorf("certificate_upload = %v", uploaded)
	}
	if kept := suite.Call(t, "certificate_delete", nil); acctest.BoolOf(kept["removed"]) || !strings.Contains(strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""), strings.ToUpper(world.Fingerprint)) {
		t.Errorf("without confirm = %v", kept)
	}
	if msg := suite.CallErr(t, "certificate_upload", map[string]any{"certificates": "not a certificate"}); !strings.Contains(msg, "PEM") {
		t.Errorf("no certificate = %q", msg)
	}

	// a subscription key: a made-up one is taken, and found invalid
	suite.DeleteLaterIfThere(t, "subscription_delete", map[string]any{"confirm": true}, "no subscription key")
	if dry := suite.Call(t, "subscription_set", map[string]any{"key": "pbsc-0123456789", "dry_run": true}); len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	suite.Call(t, "subscription_set", map[string]any{"key": "pbsc-0123456789"})
	kept := suite.Call(t, "subscription_delete", nil)
	if goes := strings.Join(acctest.Strs(t, kept["would_go"], "would_go"), ""); !strings.Contains(goes, "pbsc-0123456789") || !strings.Contains(goes, "invalid") {
		t.Errorf("without confirm = %v", kept)
	}
	if gone := suite.Call(t, "subscription_delete", map[string]any{"confirm": true}); !acctest.BoolOf(gone["removed"]) {
		t.Errorf("with confirm = %v", gone)
	}
	if msg := suite.CallErr(t, "subscription_delete", nil); !strings.Contains(msg, "no subscription key") {
		t.Errorf("once removed = %q", msg)
	}
}
