//go:build acceptance

package pbs_test

// How the server refuses a call, read as sdk/pbs/service.go says: a token it does not take, a token that may not, and values it will not take.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

func TestRefusedToken(t *testing.T) {
	t.Parallel()

	if world == nil {
		t.Skip(testenv.NotConfigured)
	}
	id, _, _ := strings.Cut(world.ReadToken, ":")
	for name, token := range map[string]string{"a wrong secret": id + ":00000000-0000-0000-0000-000000000000", "a token nobody has": "nobody@pbs!none:00000000-0000-0000-0000-000000000000"} {
		c, err := world.Client(token)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.GetVersion(t.Context())
		if !client.IsUnauthorized(err) {
			t.Errorf("%s: %v, not a refusal of the token", name, err)

			continue
		}
		if !strings.Contains(err.Error(), "authentication failed") || !strings.Contains(err.Error(), "the API token was refused") {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(err.Error(), "00000000-0000") {
			t.Errorf("%s: the error repeats the secret: %v", name, err)
		}
	}
}

func TestReaderMayNotChange(t *testing.T) {
	t.Parallel()

	_, err := reader(t).PostAdminDatastoreByStoreGc(t.Context(), testenv.Backups)
	if client.StatusCode(err) != http.StatusForbidden {
		t.Fatalf("the reader starting a garbage collection: %v", err)
	}
	if !strings.Contains(err.Error(), "permission check failed") || !strings.Contains(err.Error(), "a role on the path") {
		t.Errorf("%v", err)
	}

	// running a job it may not is refused as a bad request instead, which the client words the same
	_, err = reader(t).PostAdminVerifyByIdRun(t.Context(), testenv.VerifyLab)
	if client.StatusCode(err) != http.StatusBadRequest || !strings.Contains(err.Error(), "missing permissions 'Datastore.Verify'") || !strings.Contains(err.Error(), "a role on the path") {
		t.Errorf("the reader running a verify job: %v", err)
	}
}

func TestValuesRefused(t *testing.T) {
	t.Parallel()

	c := admin(t)
	_, err := c.GetAdminDatastoreByStoreSnapshots(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreSnapshotsOptions{BackupType: "tape"})
	if client.StatusCode(err) != http.StatusBadRequest || !strings.Contains(err.Error(), "'backup-type': value 'tape' is not defined in the enumeration") {
		t.Errorf("a backup type there is none of: %v", err)
	}

	// several values refused at once are each a message of their own
	_, err = c.PostConfigVerify(t.Context(), pbs.PostConfigVerifyRequest{Id: "bad id!", Store: "no such store!"})
	messages := client.Messages(err)
	if client.StatusCode(err) != http.StatusBadRequest || len(messages) != 3 || messages[0] != "parameter verification failed" {
		t.Fatalf("two values refused read as %q: %v", messages, err)
	}
	for _, m := range messages[1:] {
		if !strings.HasPrefix(m, "'id': ") && !strings.HasPrefix(m, "'store': ") {
			t.Errorf("%q is not a value refused", m)
		}
	}

	_, err = c.GetAdminDatastoreByStoreSnapshots(t.Context(), "gone")
	if client.StatusCode(err) != http.StatusBadRequest || !strings.Contains(err.Error(), "no such datastore 'gone'") {
		t.Errorf("a datastore there is none of: %v", err)
	}
}
