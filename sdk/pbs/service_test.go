package pbs_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

func TestBaseURL(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"pbs.example.net":                    "https://pbs.example.net:8007",
		"  pbs.example.net  ":                "https://pbs.example.net:8007",
		"https://pbs.example.net":            "https://pbs.example.net:8007",
		"https://pbs.example.net/":           "https://pbs.example.net:8007",
		"https://pbs.example.net:443/backup": "https://pbs.example.net:443/backup",
		"192.0.2.10":                         "https://192.0.2.10:8007",
		"192.0.2.10:8007":                    "https://192.0.2.10:8007",
		"[2001:db8::10]":                     "https://[2001:db8::10]:8007",
	}
	for in, want := range cases {
		got, err := pbs.BaseURL(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)

			continue
		}
		if got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}

	for in, says := range map[string]string{
		"":                       "no server address",
		"ftp://pbs.example.net":  "not https",
		"http://pbs.example.net": "not https",
		"https://":               "names no server",
		"https://pbs example:80": "does not read",
	} {
		_, err := pbs.BaseURL(in)
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v, want an error saying %q", in, err, says)
		}
	}
}

func TestToken(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{ //nolint:gosec // G101: made-up tokens
		"root@pam!mcp:0d1e2a3b-4c5d":                "root@pam!mcp:0d1e2a3b-4c5d",
		" root@pam!mcp:0d1e2a3b-4c5d" + "\n":        "root@pam!mcp:0d1e2a3b-4c5d", // as read from a file
		"PBSAPIToken=root@pam!mcp:0d1e2a3b-4c5d":    "root@pam!mcp:0d1e2a3b-4c5d",
		"reader@pbs!audit-only:aaaa:with-a-colon-x": "reader@pbs!audit-only:aaaa:with-a-colon-x",
	} {
		got, err := pbs.Token(in)
		if err != nil || got != want {
			t.Errorf("%q is %q, %v; want %q", in, got, err, want)
		}
	}

	for in, says := range map[string]string{
		"":                           "no API token",
		"root@pam!mcp=0d1e2a3b-4c5d": "as Proxmox VE writes one",
		"root@pam!mcp":               "has no secret",
		"0d1e2a3b-4c5d":              "has no secret",
		"root@pam:0d1e2a3b":          "does not read",
		"root!mcp:0d1e2a3b":          "does not read",
		"root@pam!:0d1e2a3b":         "does not read",
		"root@pam!mcp:":              "does not read",
	} {
		_, err := pbs.Token(in)
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v, want an error saying %q", in, err, says)
		}
	}
}

func TestConnect(t *testing.T) {
	t.Parallel()

	if _, err := pbs.Connect("", pbstest.Token); err == nil {
		t.Error("no address was taken")
	}
	if _, err := pbs.Connect("pbs.example.net", "root@pam!mcp"); err == nil {
		t.Error("a token with no secret was taken")
	}

	srv := pbstest.New(t)
	srv.Answer("GET /version", `{"version":"4.2","release":"16","repoid":"0123abcd"}`)
	got, err := srv.Client().GetVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "4.2" || got.Release != "16" {
		t.Errorf("the version read as %+v", got.Answer)
	}
}

// A server is trusted by its certificate's fingerprint, and one that shows another certificate is not spoken to: the token never leaves.
func TestConnectHoldsTheServerToItsFingerprint(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	other := strings.Repeat("AB:", 31) + "AB"
	trust, err := httpc.Certificate{Fingerprint: other}.TLS()
	if err != nil {
		t.Fatal(err)
	}
	c, err := pbs.Connect(srv.URL, pbstest.Token, client.WithTLS(trust), client.WithRetry(httpc.Retry{Tries: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetVersion(t.Context()); err == nil {
		t.Fatal("a server with another certificate was spoken to")
	}
	if calls := srv.Calls(); len(calls) != 0 {
		t.Errorf("the server was sent %v", calls)
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status int
		reason string
		says   []string
	}{
		{http.StatusUnauthorized, "authentication failed", []string{"authentication failed", "the API token was refused"}},
		{http.StatusUnauthorized, "permission check failed.", []string{"permission check failed", "the sign-in was refused"}},
		{http.StatusForbidden, "permission check failed", []string{"permission check failed", "a role on the path"}},
		{http.StatusBadRequest, "parameter verification failed:\n- 'ns': value does not match the regex pattern\n- 'nope': schema does not allow additional properties", []string{"parameter verification failed; 'ns': value does not match the regex pattern; 'nope': schema does not allow"}},
		{http.StatusBadRequest, "no such datastore 'gone'", []string{"no such datastore 'gone'"}},
		{http.StatusBadRequest, "missing permissions 'Datastore.Verify' on '/datastore/backups/lab'", []string{"missing permissions 'Datastore.Verify'", "a role on the path"}},
		{http.StatusNotFound, "Path '/api2/json/admin/datastore/gone/snapshots' not found.", []string{"not found", "older than Proxmox Backup Server 4.2"}},
		{http.StatusInternalServerError, "<html><body>a proxy's page</body></html>", []string{"500"}},
	}
	for _, tc := range cases {
		srv := pbstest.New(t)
		srv.Fail("GET /admin/datastore/gone/snapshots", tc.status, tc.reason)
		_, err := srv.Client().GetAdminDatastoreByStoreSnapshots(t.Context(), "gone")
		if err == nil {
			t.Errorf("%d: no error", tc.status)

			continue
		}
		if client.StatusCode(err) != tc.status {
			t.Errorf("%d: the error's status is %d", tc.status, client.StatusCode(err))
		}
		for _, says := range tc.says {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("%d: %q does not say %q", tc.status, err, says)
			}
		}
		if strings.Contains(err.Error(), "0d1e2a3b") {
			t.Errorf("%d: the error repeats the token's secret: %v", tc.status, err)
		}
	}
}

func TestSnapshotFiles(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /admin/datastore/backups/snapshots", `[{"backup-type":"vm","backup-id":"100","backup-time":1796000000,"protected":false,
		"files":[{"filename":"index.json.blob","crypt-mode":"none","size":512},{"filename":"drive-scsi0.img.fidx","crypt-mode":"encrypt","size":34359738368}]}]`)
	got, err := srv.Client().GetAdminDatastoreByStoreSnapshots(t.Context(), "backups", pbs.GetAdminDatastoreByStoreSnapshotsOptions{Ns: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Answer) != 1 || len(got.Answer[0].Files) != 2 {
		t.Fatalf("read as %+v", got.Answer)
	}
	if f := got.Answer[0].Files[1]; f.Filename != "drive-scsi0.img.fidx" || f.CryptMode != "encrypt" || f.Size != 34359738368 {
		t.Errorf("the second file read as %+v", f)
	}
	if ns := srv.Last("GET /admin/datastore/backups/snapshots").Query.Get("ns"); ns != "lab" {
		t.Errorf("the namespace was sent as %q", ns)
	}
}

func TestReadTaskLog(t *testing.T) {
	t.Parallel()

	const upid = "UPID:localhost:000002A9:0000C350:00000003:6783D4F0:garbage_collection:backups:root@pam:"
	srv := pbstest.New(t)
	srv.AnswerWhole("GET /nodes/localhost/tasks/"+upid+"/log", `{"data":[{"n":1,"t":"starting garbage collection on store backups"},{"n":2,"t":"TASK OK"}],"total":2}`)
	got, err := srv.Client().ReadTaskLog(t.Context(), upid, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || len(got.Lines) != 2 || got.Lines[1].T != "TASK OK" || got.Lines[1].N != 2 {
		t.Errorf("read as %+v", got)
	}
	sent := srv.Last("GET /nodes/localhost/tasks/" + upid + "/log").Query
	if sent.Get("start") != "1" || sent.Get("limit") != "50" {
		t.Errorf("asked for %v", sent)
	}

	srv.AnswerWhole("GET /nodes/localhost/tasks/"+upid+"/log", `{"data":[]}`)
	if _, err := srv.Client().ReadTaskLog(t.Context(), upid, 0, 50); err == nil || !strings.Contains(err.Error(), "without saying how long") {
		t.Errorf("a log with no length: %v", err)
	}

	srv.Fail("GET /nodes/localhost/tasks/"+upid+"/log", http.StatusBadRequest, "no such task")
	if _, err := srv.Client().ReadTaskLog(t.Context(), upid, 0, 50); err == nil {
		t.Error("a refusal read as a log")
	}

	if _, err := srv.Client().ReadTaskLog(t.Context(), upid, -1, 0); err == nil {
		t.Error("a log read from line -1")
	}
}

func TestParseUPID(t *testing.T) {
	t.Parallel()

	got, err := pbs.ParseUPID(`UPID:localhost:000002A9:0000C350:00000003:6783D4F0:backup:backups\x3avm-100:writer@pbs!backup:`)
	if err != nil {
		t.Fatal(err)
	}
	want := pbs.UPID{Node: "localhost", PID: 0x2A9, PStart: 0xC350, Task: 3, Started: time.Unix(0x6783D4F0, 0).UTC(), Type: "backup", ID: "backups:vm/100", User: "writer@pbs!backup"}
	if got != want {
		t.Errorf("read as %+v, want %+v", got, want)
	}

	got, err = pbs.ParseUPID(`UPID:localhost:000002A9:0000C350:00000000:6783D4F0:verificationjob:backups\x3averify\x2dall:root@pam:`)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "backups:verify-all" {
		t.Errorf("the ID read as %q", got.ID)
	}

	for _, bad := range []string{
		"",
		"UPID:localhost",
		"PID:localhost:000002A9:0000C350:00000000:6783D4F0:backup:x:root@pam:",
		"UPID:localhost:000002A9:0000C350:00000000:6783D4F0:backup:x:root@pam",
		"UPID:localhost:nothex:0000C350:00000000:6783D4F0:backup:x:root@pam:",
		`UPID:localhost:000002A9:0000C350:00000000:6783D4F0:backup:x\xZZ:root@pam:`,
		`UPID:localhost:000002A9:0000C350:00000000:6783D4F0:backup:x\:root@pam:`,
	} {
		if _, err := pbs.ParseUPID(bad); err == nil {
			t.Errorf("%q read as a task ID", bad)
		}
	}
}

func TestUnauthorized(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Unauthorized()
	_, err := srv.Client().GetVersion(t.Context())
	if !client.IsUnauthorized(err) {
		t.Fatalf("%v is not a refusal of the token", err)
	}
	if _, ok := errors.AsType[*client.StatusError](err); !ok {
		t.Errorf("%T is not a status error", err)
	}
}
