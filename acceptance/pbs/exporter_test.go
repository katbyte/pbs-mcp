//go:build acceptance

package pbs_test

// The reads pbs-exporter makes (github.com/katbyte/pbs-metrics, api-defs/README.md), each as the token that may only look, with the grants
// docs/connecting.md gives one, and each field the exporter reads checked against what furnish.sh made.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

func TestExporterVersion(t *testing.T) {
	t.Parallel()

	got, err := client.Record(reader(t).GetVersion(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "4.2" || got.Release == "" {
		t.Errorf("the version read as %+v", got)
	}
}

func TestExporterDatastores(t *testing.T) {
	t.Parallel()

	got, err := reader(t).GetAdminDatastore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stores := map[string]pbs.GetAdminDatastoreAnswer{}
	for _, s := range got.Answer {
		stores[s.Store] = s
	}
	for _, name := range []string{testenv.Backups, testenv.Archive, testenv.Spare, testenv.Parked} {
		if _, ok := stores[name]; !ok {
			t.Errorf("%s is not listed: %+v", name, got.Answer)
		}
	}
	if m := stores[testenv.Spare].Maintenance; m != "read-only,message=moving disks" {
		t.Errorf("%s's maintenance read as %q", testenv.Spare, m)
	}
	if m := stores[testenv.Parked].Maintenance; m != "offline" {
		t.Errorf("%s's maintenance read as %q", testenv.Parked, m)
	}
	if s := stores[testenv.Backups]; s.Maintenance != "" || s.BackendType != "filesystem" {
		t.Errorf("%s read as %+v", testenv.Backups, s)
	}
}

func TestExporterUsage(t *testing.T) {
	t.Parallel()

	got, err := reader(t).GetStatusDatastoreUsage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got.Answer, func(u pbs.GetStatusDatastoreUsageAnswer) bool { return u.Store == testenv.Backups })
	if i < 0 {
		t.Fatalf("%s has no usage: %+v", testenv.Backups, got.Answer)
	}
	u := got.Answer[i]
	if u.Total <= 0 || u.Used <= 0 || u.Avail <= 0 || u.Error != "" {
		t.Errorf("%s's usage read as %+v", testenv.Backups, u)
	}
	if u.GcStatus == nil || u.GcStatus.DiskChunks == 0 {
		t.Errorf("%s's last garbage collection read as %+v", testenv.Backups, u.GcStatus)
	}

	// an offline datastore says why it has no sizes
	j := slices.IndexFunc(got.Answer, func(u pbs.GetStatusDatastoreUsageAnswer) bool { return u.Store == testenv.Parked })
	if j >= 0 && got.Answer[j].Error == "" && got.Answer[j].Avail != -1 {
		t.Errorf("%s is offline, and its usage read as %+v", testenv.Parked, got.Answer[j])
	}
}

func TestExporterNamespacesAndSnapshots(t *testing.T) {
	t.Parallel()

	c := reader(t)
	namespaces, err := c.GetAdminDatastoreByStoreNamespace(t.Context(), testenv.Backups)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(namespaces.Answer, func(n pbs.GetAdminDatastoreByStoreNamespaceAnswer) bool { return n.Ns == testenv.Lab }) {
		t.Errorf("%s is not among the namespaces: %+v", testenv.Lab, namespaces.Answer)
	}

	lab, err := c.GetAdminDatastoreByStoreSnapshots(t.Context(), testenv.Backups, pbs.GetAdminDatastoreByStoreSnapshotsOptions{Ns: testenv.Lab})
	if err != nil {
		t.Fatal(err)
	}
	if len(lab.Answer) != 1 {
		t.Fatalf("%s holds %+v, and furnish.sh made one backup there", testenv.Lab, lab.Answer)
	}
	s := lab.Answer[0]
	if s.BackupType != "vm" || s.BackupId != "100" || s.Comment != "lab-web" || s.Size <= 0 || s.Protected {
		t.Errorf("the backup in %s read as %+v", testenv.Lab, s)
	}
	if s.Verification == nil || s.Verification.State != "ok" {
		t.Errorf("the backup in %s was verified, and its verification read as %+v", testenv.Lab, s.Verification)
	}
	if age := time.Since(time.Unix(int64(s.BackupTime), 0)); age < 71*time.Hour || age > 30*24*time.Hour {
		t.Errorf("the backup in %s was taken 3 days before the server was made, and its time reads as %s ago", testenv.Lab, age)
	}

	root, err := c.GetAdminDatastoreByStoreSnapshots(t.Context(), testenv.Backups)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(root.Answer, func(s pbs.GetAdminDatastoreByStoreSnapshotsAnswer) bool {
		return s.Verification != nil && s.Verification.State == "failed"
	}) {
		t.Errorf("no backup in %s failed its verify: %+v", testenv.Backups, root.Answer)
	}
	if !slices.ContainsFunc(root.Answer, func(s pbs.GetAdminDatastoreByStoreSnapshotsAnswer) bool { return s.Protected }) {
		t.Errorf("no backup in %s is protected", testenv.Backups)
	}
}

func TestExporterJobs(t *testing.T) {
	t.Parallel()

	c := reader(t)
	gc, err := c.GetAdminGc(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(gc.Answer, func(g pbs.GetAdminGcAnswer) bool { return g.Store == testenv.Backups })
	if i < 0 {
		t.Fatalf("%s has no garbage collection: %+v", testenv.Backups, gc.Answer)
	}
	if g := gc.Answer[i]; g.Schedule != "daily" || !strings.HasPrefix(g.LastRunState, "WARNINGS: ") || g.LastRunEndtime == 0 || g.NextRun == 0 {
		t.Errorf("%s's garbage collection read as %+v", testenv.Backups, g)
	}

	verify, err := c.GetAdminVerify(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]pbs.GetAdminVerifyAnswer{}
	for _, v := range verify.Answer {
		states[v.Id] = v
	}
	if v := states[testenv.VerifyLab]; v.Store != testenv.Backups || v.LastRunState != "OK" || !strings.HasPrefix(v.LastRunUpid, "UPID:") || v.LastRunEndtime == 0 {
		t.Errorf("%s read as %+v", testenv.VerifyLab, v)
	}
	if v := states[testenv.VerifyAll]; v.LastRunState == "OK" || v.LastRunState == "" || v.NextRun == 0 {
		t.Errorf("%s found damage, and read as %+v", testenv.VerifyAll, v)
	}

	prune, err := c.GetAdminPrune(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	prunes := map[string]pbs.GetAdminPruneAnswer{}
	for _, p := range prune.Answer {
		prunes[p.Id] = p
	}
	if p := prunes[testenv.PruneDaily]; p.Disable || p.LastRunState != "OK" || p.Schedule != "daily" {
		t.Errorf("%s read as %+v", testenv.PruneDaily, p)
	}
	if p := prunes[testenv.PruneArchive]; !p.Disable {
		t.Errorf("%s is turned off, and read as %+v", testenv.PruneArchive, p)
	}

	// a job from another server is listed only to a token with RemoteAudit there, which the reader has
	sync, err := c.GetAdminSync(t.Context(), pbs.GetAdminSyncOptions{SyncDirection: "all"})
	if err != nil {
		t.Fatal(err)
	}
	syncs := map[string]pbs.GetAdminSyncAnswer{}
	for _, s := range sync.Answer {
		syncs[s.Id] = s
	}
	// a job made without a direction pulls, and is listed without one
	if s := syncs[testenv.CopyToArchive]; s.LastRunState != "OK" || s.SyncDirection != "" {
		t.Errorf("%s read as %+v", testenv.CopyToArchive, s)
	}
	if s := syncs[testenv.CopyOffsite]; s.Remote != testenv.Offsite || s.LastRunState == "OK" || s.LastRunState == "" {
		t.Errorf("%s fails, and read as %+v", testenv.CopyOffsite, s)
	}
}

func TestExporterTasks(t *testing.T) {
	t.Parallel()

	c := reader(t)
	since, all := int(time.Now().Add(-30*24*time.Hour).Unix()), 0
	tasks, err := c.GetNodesByNodeTasks(t.Context(), pbs.Node, pbs.GetNodesByNodeTasksOptions{Since: &since, Limit: &all})
	if err != nil {
		t.Fatal(err)
	}

	for _, task := range tasks.Answer {
		if task.WorkerType == "" || task.Starttime == 0 {
			t.Errorf("a task read as %+v", task)
		}
	}
	if !slices.ContainsFunc(tasks.Answer, func(task pbs.GetNodesByNodeTasksAnswer) bool {
		return task.WorkerType == "syncjob" && task.Status != "OK"
	}) {
		t.Error("the failed sync is not among the tasks")
	}

	// a backup's task names its group only, whatever the namespace; the first line of its log names the snapshot, namespace and all
	found := false
	for _, task := range tasks.Answer {
		if task.WorkerType != "backup" || task.WorkerId != testenv.Backups+":vm/100" || task.Status != "OK" {
			continue
		}
		log, err := c.ReadTaskLog(t.Context(), task.Upid, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(log.Lines) != 1 || log.Total < 2 {
			t.Fatalf("the first line of %s's log read as %+v", task.Upid, log)
		}
		if strings.Contains(log.Lines[0].T, `"ns/`+testenv.Lab+`/vm/100/`) {
			found = true
		}
	}
	if !found {
		t.Errorf("no backup of vm/100 says in its log's first line it went to %s", testenv.Lab)
	}
}
