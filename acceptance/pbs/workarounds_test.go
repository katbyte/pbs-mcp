//go:build acceptance

package pbs_test

// What the server answers where its description is wrong, each as its workaround in sdk/pandorest/workarounds says: the unit tests there prove the
// description still has the fault, and these that the server answers as the workaround makes the client read it.

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// pbs-snapshot-files: a snapshot's files are records.
func TestSnapshotFilesAreRecords(t *testing.T) {
	t.Parallel()

	got, err := reader(t).GetAdminDatastoreByStoreSnapshots(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreSnapshotsOptions{BackupType: "host", BackupId: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Answer) != 1 {
		t.Fatalf("host/laptop has %d backups, and furnish.sh made one", len(got.Answer))
	}
	files := map[string]int64{}
	for _, f := range got.Answer[0].Files {
		if f.CryptMode != "none" {
			t.Errorf("%s is %q, and furnish.sh encrypts nothing", f.Filename, f.CryptMode)
		}
		files[f.Filename] = f.Size
	}
	for _, name := range []string{"root.pxar.didx", "catalog.pcat1.didx", "index.json.blob"} {
		if files[name] <= 0 {
			t.Errorf("%s is not among the files, with a size: %+v", name, got.Answer[0].Files)
		}
	}
}

// pbs-task-log: a task's log is its lines, with how many there are beside them.
func TestTaskLogLines(t *testing.T) {
	t.Parallel()

	c := reader(t)
	tasks, err := c.GetNodesByNodeTasks(t.Context(), pbs.Node, pbs.GetNodesByNodeTasksOptions{Typefilter: "prunejob"})
	if err != nil || len(tasks.Answer) == 0 {
		t.Fatalf("the prune tasks: %+v, %v", tasks.Answer, err)
	}
	upid := tasks.Answer[0].Upid

	whole, err := c.ReadTaskLog(t.Context(), upid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if whole.Total < 2 || len(whole.Lines) != whole.Total {
		t.Fatalf("the whole log read as %d lines of %d", len(whole.Lines), whole.Total)
	}
	for i, line := range whole.Lines {
		if line.N != int64(i+1) {
			t.Errorf("line %d is numbered %d", i+1, line.N)
		}
	}
	if last := whole.Lines[len(whole.Lines)-1].T; !strings.HasSuffix(last, "TASK OK") {
		t.Errorf("the log ends %q", last)
	}

	// lines are counted from 1, so the second is line 2
	part, err := c.ReadTaskLog(t.Context(), upid, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(part.Lines) != 1 || part.Lines[0] != whole.Lines[1] || part.Total != whole.Total {
		t.Errorf("the second line read as %+v, of the whole %+v", part, whole.Lines[1])
	}
}

// pbs-node-fields: the DNS and network settings answer fields their description leaves out.
func TestNodeFields(t *testing.T) {
	t.Parallel()

	c := admin(t)
	dns, err := client.Record(c.GetNodesByNodeDns(t.Context(), pbs.Node))
	if err != nil {
		t.Fatal(err)
	}
	if dns.Options == "" || len(dns.Digest) != 64 {
		t.Errorf("the DNS settings read as %+v", dns)
	}

	network, err := c.GetNodesByNodeNetwork(t.Context(), pbs.Node)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(network.Answer, func(n pbs.GetNodesByNodeNetworkAnswer) bool { return n.Name == "eth0" })
	if i < 0 {
		t.Fatalf("eth0 is not listed: %+v", network.Answer)
	}
	if n := network.Answer[i]; n.Iface != "eth0" || len(n.Digest) != 64 {
		t.Errorf("eth0 read as %+v", n)
	}
}

// pbs-apt-digest: a repository file's digest is its 32 bytes.
func TestAptDigest(t *testing.T) {
	t.Parallel()

	got, err := client.Record(admin(t).GetNodesByNodeAptRepositories(t.Context(), pbs.Node))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) == 0 {
		t.Fatal("no repository file is listed")
	}
	for _, f := range got.Files {
		if len(f.Digest) != 32 {
			t.Errorf("%s's digest is %d numbers", f.Path, len(f.Digest))
		}
	}
}

// pbs-downloads: a backup's files are downloaded as they are.
func TestDownloads(t *testing.T) {
	t.Parallel()

	c := reader(t)
	snapshots, err := c.GetAdminDatastoreByStoreSnapshots(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreSnapshotsOptions{BackupType: "host", BackupId: "laptop"})
	if err != nil || len(snapshots.Answer) != 1 {
		t.Fatalf("host/laptop: %+v, %v", snapshots.Answer, err)
	}
	when := snapshots.Answer[0].BackupTime

	// the reader may look at a backup's list of files, and not take its contents
	_, err = c.GetAdminDatastoreByStoreDownloadDecoded(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreDownloadDecodedOptions{BackupType: "host", BackupId: "laptop", BackupTime: &when, FileName: "index.json.blob"})
	if client.StatusCode(err) != http.StatusForbidden {
		t.Errorf("the reader downloading a backup's file: %v", err)
	}

	decoded, err := admin(t).GetAdminDatastoreByStoreDownloadDecoded(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreDownloadDecodedOptions{BackupType: "host", BackupId: "laptop", BackupTime: &when, FileName: "index.json.blob"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := decoded.Bytes(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var index struct {
		BackupID string `json:"backup-id"`
		Files    []any  `json:"files"`
	}
	if err := json.Unmarshal(text, &index); err != nil || index.BackupID != "laptop" || len(index.Files) == 0 {
		t.Errorf("the backup's index read as %+v, %v: %.200s", index, err, text)
	}

	raw, err := admin(t).GetAdminDatastoreByStoreDownload(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreDownloadOptions{BackupType: "host", BackupId: "laptop", BackupTime: &when, FileName: "index.json.blob"})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := raw.Bytes(1 << 20)
	if err != nil || len(blob) <= len(text)/4 || json.Valid(blob) {
		t.Errorf("the backup's index as kept is %d bytes, %v; a blob with a header, not the JSON", len(blob), err)
	}
}

// pbs-job-runs: running a job answers the task it started, though the description says it answers nothing. Each job here changes nothing the other
// tests read: the lab is verified already, the daily prune keeps more than any group has, and the copy has copied all there is. The test waits for
// them to end before the tests that read how the jobs last ran.
//
//nolint:paralleltest // the parallel tests start only once it is done
func TestJobRuns(t *testing.T) {
	c := admin(t)
	for kind, run := range map[string]func() (*string, error){
		"verificationjob": func() (*string, error) {
			got, err := c.PostAdminVerifyByIdRun(t.Context(), testenv.VerifyLab)

			return got.Answer, err
		},
		"prunejob": func() (*string, error) {
			got, err := c.PostAdminPruneByIdRun(t.Context(), testenv.PruneDaily)

			return got.Answer, err
		},
		"syncjob": func() (*string, error) {
			got, err := c.PostAdminSyncByIdRun(t.Context(), testenv.CopyToArchive)

			return got.Answer, err
		},
	} {
		upid, err := run()
		if err != nil {
			t.Errorf("running a %s: %v", kind, err)

			continue
		}
		if upid == nil {
			t.Errorf("running a %s answered no task", kind)

			continue
		}
		if id, err := pbs.ParseUPID(*upid); err != nil || id.Type != kind {
			t.Errorf("running a %s answered %q: %+v, %v", kind, *upid, id, err)

			continue
		}
		endOf(t.Context(), t, c, *upid)
	}
}

// errOf is the error a call answers, for a test that looks at nothing else.
func errOf[T any](_ T, err error) error {
	return err
}

// taskEnd is the line a task's log gets as it ends.
var taskEnd = regexp.MustCompile(`: TASK (OK|WARNINGS|ERROR)`)

// endOf waits for a task to end, by the line its log gets as it ends, and gives that line: TASK OK, or TASK ERROR and why. Under emulation the server
// can lose track of a task it runs, so where it says a task stands is not to be trusted there.
func endOf(ctx context.Context, t *testing.T, c *pbs.Client, upid string) string {
	t.Helper()

	// a cleanup waits too, once the test's own context is done
	ctx = context.WithoutCancel(ctx)
	for range 300 {
		log, err := c.ReadTaskLog(ctx, upid, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		// each line starts with its time, 2026-12-22T23:24:13+00:00: TASK OK, and a request under way when a client went can be logged after it
		for _, line := range slices.Backward(log.Lines) {
			if taskEnd.MatchString(line.T) {
				return line.T
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s had not ended after 5 minutes", upid)

	return ""
}

// pbs-job-depth: a job's max-depth is absent when it reaches every namespace below its own, and 0 when it reaches none.
func TestJobDepth(t *testing.T) {
	t.Parallel()

	jobs, err := reader(t).GetAdminVerify(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	depth := map[string]*int64{}
	for _, j := range jobs.Answer {
		depth[j.Id] = j.MaxDepth
	}
	if all, ok := depth[testenv.VerifyAll]; !ok || all != nil {
		t.Errorf("verify-all reaches every namespace, and its max-depth reads %v", all)
	}
	if lab := depth[testenv.VerifyLab]; lab == nil || *lab != 0 {
		t.Errorf("verify-lab reaches no namespace below lab, and its max-depth reads %v", lab)
	}
}

// pbs-task-starts: a one-off pull answers the task it started, though the description says it answers nothing. It copies a group there is not, so
// it changes nothing.
//
//nolint:paralleltest // it runs a task the parallel tests would see
func TestTaskStarts(t *testing.T) {
	c := admin(t)
	got, err := c.PostPull(t.Context(), pbs.PostPullRequest{Store: testenv.Archive, RemoteStore: testenv.Backups, GroupFilter: []string{"group:host/sdk-none"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer == nil {
		t.Fatal("a pull answered no task")
	}
	if id, err := pbs.ParseUPID(*got.Answer); err != nil || id.Type != "sync" {
		t.Errorf("a pull answered %q: %+v, %v", *got.Answer, id, err)
	}
	endOf(t.Context(), t, c, *got.Answer)
}

// pbs-namespace-removed: removing a namespace answers what went with it, though the description says it answers nothing.
func TestNamespaceRemoved(t *testing.T) {
	t.Parallel()

	const ns = "sdk-removed"
	c := admin(t)
	if _, err := c.PostAdminDatastoreByStoreNamespace(t.Context(), testenv.Archive, pbs.PostAdminDatastoreByStoreNamespaceRequest{Name: ns}); err != nil {
		t.Fatal(err)
	}
	if err := world.Backup(t.Context(), testenv.Archive, ns, "sdk-host"); err != nil {
		t.Fatal(err)
	}
	got, err := c.DeleteAdminDatastoreByStoreNamespace(t.Context(), testenv.Archive, pbs.DeleteAdminDatastoreByStoreNamespaceOptions{Ns: ns, DeleteGroups: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer == nil || got.Answer.RemovedGroups != 1 || got.Answer.RemovedSnapshots != 1 {
		t.Errorf("removing a namespace with one backup answered %+v", got.Answer)
	}
}

// pbs-key-made: making an encryption key answers the key, as a key file, though the description says it answers nothing.
func TestKeyMade(t *testing.T) {
	t.Parallel()

	const id = "sdk-key"
	c := admin(t)
	got, err := c.PostConfigEncryptionKeys(t.Context(), pbs.PostConfigEncryptionKeysRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	// a key is removed only once archived
	t.Cleanup(func() {
		if _, err := c.PostConfigEncryptionKeysById(context.Background(), id, pbs.PostConfigEncryptionKeysByIdRequest{}); err != nil {
			t.Error(err)
		}
		if _, err := c.DeleteConfigEncryptionKeysById(context.Background(), id); err != nil {
			t.Error(err)
		}
	})
	var key struct{ Data, Fingerprint string }
	if err := json.Unmarshal(got.Answer, &key); err != nil || key.Data == "" || key.Fingerprint == "" {
		t.Errorf("making a key answered %d bytes: %v", len(got.Answer), err)
	}
}
