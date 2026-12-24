package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// server_info says what the server is in its own words, and what the token may do, sorted by path.
func TestServerInfoSaysWhatTheServerIsAndWhatTheTokenMayDo(t *testing.T) {
	t.Parallel()

	srv := standIn(t)
	out := session(t, srv, Options{}).Call(t, "server_info", nil)

	want := map[string]any{"address": srv.URL, "version": "4.2.16", "fingerprint": "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89", "kernel": "Linux 6.8.12-4-pve", "cpu": "QEMU Virtual CPU version 2.5+", "subscription": "notfound"}
	for field, value := range want {
		if out[field] != value {
			t.Errorf("%s = %v, want %v", field, out[field], value)
		}
	}
	if acctest.Num(t, out["cpus"], "cpus") != 4 || acctest.Decimal(t, out["memory_bytes"], "memory_bytes") != 8589934592 || acctest.Decimal(t, out["root_used_bytes"], "root_used_bytes") != 14427201536 || acctest.Num(t, out["uptime_seconds"], "uptime_seconds") != 90061 || out["booted"] == "" {
		t.Errorf("the hardware and uptime read as %v", out)
	}
	privs := acctest.Object(t, out["privileges"], "privileges")
	if got := acctest.Strs(t, privs["/"], "/"); len(got) != 2 || got[0] != "Datastore.Audit" || got[1] != "Sys.Audit" {
		t.Errorf("the privileges on / = %v", got)
	}
	// a privilege held as false is not one the token holds
	if got := acctest.Strs(t, privs["/datastore"], "/datastore"); len(got) != 1 {
		t.Errorf("the privileges on /datastore = %v, want the one it holds", got)
	}
	if out["pbs_mcp_version"] == "" || out["note"] != nil {
		t.Errorf("the build is %v and the note %v", out["pbs_mcp_version"], out["note"])
	}
}

// A token that may only look is told so when the tools that change something are registered, as the server refuses every one of them; one that
// may not see the server's own state, backups or other servers is told what it is missing, and still gets the version.
func TestServerInfoSaysWhatTheTokenIsMissing(t *testing.T) {
	t.Parallel()

	srv := standIn(t)
	note := session(t, srv, Options{EnableWrite: true}).Call(t, "server_info", nil)["note"]
	if !strings.Contains(acctest.Str(note), "the token may only look") {
		t.Errorf("with writes registered for a token that may only look, the note = %v", note)
	}

	srv = standIn(t)
	srv.Answer("GET /access/permissions", `{"/":{"Sys.Audit":false}}`)
	srv.Fail("GET /nodes/localhost/status", http.StatusForbidden, "permission check failed")
	out := session(t, srv, Options{}).Call(t, "server_info", nil)
	for _, want := range []string{"Sys.Audit on /system", "the Audit role on /datastore", "Remote.Audit on /remote"} {
		if !strings.Contains(acctest.Str(out["note"]), want) {
			t.Errorf("the note = %v, want it to say %q", out["note"], want)
		}
	}
	if out["version"] != "4.2.16" || out["kernel"] != nil {
		t.Errorf("a token that may not see the server answered %v", out)
	}
}

// A server that refuses the token says so, in words that say what to do and do not quote the secret.
func TestServerInfoSaysTheTokenWasRefused(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Unauthorized()
	msg := session(t, srv, Options{}).CallErr(t, "server_info", nil)
	_, secret, _ := strings.Cut(pbstest.Token, ":")
	if !strings.Contains(msg, "the API token was refused") || strings.Contains(msg, secret) {
		t.Errorf("a refused token = %q", msg)
	}
}
