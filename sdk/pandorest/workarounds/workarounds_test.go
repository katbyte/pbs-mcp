package workarounds_test

import (
	"testing"

	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/importer"
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
)

// root is the repository root from this package, which is where the service's paths are relative to.
const root = "../../.."

// load reads a fresh copy of a service's vendored description, the highest version there is, as pandorest's importer reads it.
func load(service string) (*openapi.Spec, error) {
	svc, _ := config.Find(workarounds.Services, service)
	svc, err := svc.In(root).Resolve()
	if err != nil {
		return nil, err
	}

	return importer.LoadDocument(svc, nil)
}

// Every workaround fixes a bug the vendored description has, and would notice it gone: one a refreshed description no longer needs fails the import
// and names itself, rather than doing nothing for ever.
func TestWorkarounds(t *testing.T) {
	t.Parallel()

	if err := pandorest.Verify(workarounds.All, load); err != nil {
		t.Fatal(err)
	}
}

func TestServices(t *testing.T) {
	t.Parallel()

	svc, ok := config.Find(workarounds.Services, workarounds.Service)
	if !ok {
		t.Fatalf("no service named %s", workarounds.Service)
	}
	svc, err := svc.In(root).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if svc.Version == "" || svc.Spec == "" || svc.Definitions == "" {
		t.Errorf("the service resolved to %+v: a description and where its definitions go", svc)
	}

	for _, w := range workarounds.All {
		if w.Service() != workarounds.Service {
			t.Errorf("%s is for %s, which is no service here", w.Name(), w.Service())
		}
	}
}

// A workaround fails rather than doing nothing once the description is fixed: each is applied to a description that has its fault taken out.
func TestWorkaroundsNoticeAFix(t *testing.T) {
	t.Parallel()

	for _, w := range workarounds.All {
		t.Run(w.Name(), func(t *testing.T) {
			t.Parallel()

			spec, err := load(workarounds.Service)
			if err != nil {
				t.Fatal(err)
			}
			// the fault fixed once, by the workaround itself: a second time finds nothing to fix
			if err := w.Apply(spec); err != nil {
				t.Fatalf("applied to the vendored description: %v", err)
			}
			if err := w.Apply(spec); err == nil {
				t.Error("applied to a description without its fault, it did not fail")
			}
		})
	}
}

// A workaround that cannot find what it fixes says so: the call it fixes taken out of the description fails it.
func TestWorkaroundsNoticeACallGone(t *testing.T) {
	t.Parallel()

	gone := map[string]string{
		"pbs-snapshot-files":    "/api2/json/admin/datastore/{store}/snapshots",
		"pbs-task-log":          "/api2/json/nodes/{node}/tasks/{upid}/log",
		"pbs-node-fields":       "/api2/json/nodes/{node}/dns",
		"pbs-apt-digest":        "/api2/json/nodes/{node}/apt/repositories",
		"pbs-downloads":         "/api2/json/admin/datastore/{store}/download",
		"pbs-job-runs":          "/api2/json/admin/verify/{id}/run",
		"pbs-job-depth":         "/api2/json/admin/verify",
		"pbs-task-starts":       "/api2/json/pull",
		"pbs-namespace-removed": "/api2/json/admin/datastore/{store}/namespace",
		"pbs-key-made":          "/api2/json/config/encryption-keys",
		"pbs-backup-log":        "/api2/json/admin/datastore/{store}/upload-backup-log",
	}
	for _, w := range workarounds.All {
		t.Run(w.Name(), func(t *testing.T) {
			t.Parallel()

			path, ok := gone[w.Name()]
			if !ok {
				t.Fatalf("%s is not given a call to take away here", w.Name())
			}
			spec, err := load(workarounds.Service)
			if err != nil {
				t.Fatal(err)
			}
			delete(spec.Paths, path)
			if err := w.Apply(spec); err == nil {
				t.Errorf("applied with %s taken out, it did not fail", path)
			}
		})
	}
}
