//go:build acceptance

package pbs_test

// The read sweep: every read the client has, called against the server furnish.sh filled, and its answer decoded. The tests beside it prove the
// shapes the tools rely on field by field; the sweep proves every answer lands whole in its model, a key the model has no field for being a failure.
// It also notes the shape of every answer, from which the import types the reads the description leaves untyped (api-defs/pbs-answers-<version>.json).
//
// The sweep is pandorest's (github.com/katbyte/pandorest/sweep): what is here is what it is asked about, and the reads it leaves alone.

import (
	"context"
	"encoding/base64"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/shapes"
	"github.com/katbyte/pandorest/sweep"
	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// service is the service sdk/pbs was generated for, at the version checked in.
func service(t *testing.T) config.Service {
	t.Helper()

	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("../..").Resolve()
	if err != nil {
		t.Fatal(err)
	}

	return svc
}

// noted keeps what the reads answered once the test is done, from which the import types the answers the description leaves untyped.
func noted(t *testing.T) *shapes.Notes {
	t.Helper()

	svc := service(t)
	notes := &shapes.Notes{Rules: svc.AnswerRules}
	t.Cleanup(func() {
		if err := notes.Save(svc.Path(svc.AnswersPath(svc.Version))); err != nil {
			t.Error(err)
		}
	})

	return notes
}

// Why the test server cannot answer some reads as a real one would.
const (
	noRealTape  = "the test server's tape drive is a virtual one, which the lists of drives and changers leave out"
	noTapeJob   = "the test server is given no tape backup job; the tape tests make one and remove it"
	noTapeData  = "the test server's tapes are labelled but never written; the tape tests write one and erase it again"
	noTapeKey   = "the test server's build makes no tape encryption key"
	virtualTape = "a virtual tape drive answers only what every drive does, and this is an LTO drive's"
	noSystemd   = "the test server runs in a container without systemd"
	upgrade     = "it starts the backup protocol, which the client switches the connection to; it is not a call"
	rootOnly    = "only root@pam may, and no token is root"
	noDisk      = "the test server has no disks of its own"
	noInternet  = "it fetches from Proxmox's servers, which the test server may not reach"
	noDirectory = "making a directory realm checks the directory answers, and the test server has none"
	noACME      = "an ACME account is registered with a certificate authority, which the test server cannot reach"
	notThere    = "is a server that is not there"
	noUpdate    = "the tests refresh the package lists, so whether an update is known depends on whether one is out that day"
)

// TestReadSweep calls every read, as the token that may do everything.
func TestReadSweep(t *testing.T) {
	t.Parallel()

	c := admin(t)
	ctx := t.Context()
	svc := service(t)
	defs, err := definitions.Load(svc.Path(svc.Definitions))
	if err != nil {
		t.Fatal(err)
	}

	// the protected backup of vm/100, which has a note, and a file in its archive
	snapshots, err := c.GetAdminDatastoreByStoreSnapshots(ctx, testenv.Backups, pbs.GetAdminDatastoreByStoreSnapshotsOptions{BackupType: "vm", BackupId: "100"})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(snapshots.Answer, func(s pbs.GetAdminDatastoreByStoreSnapshotsAnswer) bool { return s.Protected })
	if i < 0 {
		t.Fatalf("no backup of vm/100 is protected: %+v", snapshots.Answer)
	}
	backupTime := snapshots.Answer[i].BackupTime
	archive, err := c.GetAdminDatastoreByStoreCatalog(ctx, testenv.Backups, pbs.GetAdminDatastoreByStoreCatalogOptions{BackupType: "vm", BackupId: "100", BackupTime: &backupTime, Filepath: base64Path("/root.pxar.didx")})
	if err != nil || len(archive.Answer) == 0 || !archive.Answer[0].Leaf {
		t.Fatalf("the files in the archive of vm/100: %+v, %v", archive.Answer, err)
	}

	// a task that has ended, and a time the package manager ran
	tasks, err := c.GetNodesByNodeTasks(ctx, pbs.Node, pbs.GetNodesByNodeTasksOptions{Typefilter: "garbage_collection", Store: testenv.Backups})
	if err != nil {
		t.Fatal(err)
	}
	j := slices.IndexFunc(tasks.Answer, func(task pbs.GetNodesByNodeTasksAnswer) bool { return task.Endtime != 0 })
	if j < 0 {
		t.Fatalf("no garbage collection of %s has ended: %+v", testenv.Backups, tasks.Answer)
	}
	history, err := c.GetNodesByNodeAptHistory(ctx, pbs.Node)
	if err != nil || len(history.Answer) == 0 {
		t.Fatalf("the package manager's history: %+v, %v", history.Answer, err)
	}

	// a tape labelled into the pool, which is in the drive's changer
	tapes, err := c.GetTapeMediaList(ctx, pbs.GetTapeMediaListOptions{Pool: testenv.TapePool})
	if err != nil || len(tapes.Answer) == 0 {
		t.Fatalf("the tapes in %s: %+v, %v", testenv.TapePool, tapes.Answer, err)
	}

	// a webhook, which furnish.sh cannot make: the tool it makes things with takes its method for one of its own
	const webhook = "hook-sweep"
	cleanup := context.WithoutCancel(ctx)
	_, _ = c.DeleteConfigNotificationsEndpointsWebhookByName(cleanup, webhook)
	if _, err := c.PostConfigNotificationsEndpointsWebhook(ctx, pbs.PostConfigNotificationsEndpointsWebhookRequest{Name: webhook, Url: "https://hook.example.net/pbs", Method: "post"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := c.DeleteConfigNotificationsEndpointsWebhookByName(cleanup, webhook); err != nil {
			t.Errorf("removing the webhook: %v", err)
		}
	})

	sweep.Sweep{
		Definitions: defs,
		Client:      c,
		StatusCode:  client.StatusCode,
		Strict:      true,
		Notes:       noted(t),
		Fixtures: sweep.Fixtures{
			Path: map[string]string{
				"node": pbs.Node, "store": testenv.Backups, "upid": tasks.Answer[j].Upid,
				"userid": "audit@pbs", "token-name": "reader", "id": "recovery",
				"admin/prune/id": testenv.PruneDaily, "config/prune/id": testenv.PruneDaily,
				"admin/sync/id": testenv.CopyToArchive, "config/sync/id": testenv.CopyToArchive,
				"admin/verify/id": testenv.VerifyAll, "config/verify/id": testenv.VerifyAll,
				"config/datastore/name": testenv.Backups, "config/remote/name": testenv.Offsite,
				"service": "proxmox-backup-proxy", "iface": "eth0",
				"gotify/name": "gotify-ops", "smtp/name": "smtp-ops", "sendmail/name": "mail-to-root", "webhook/name": webhook,
				"matchers/name": "match-errors", "targets/name": "gotify-ops",
				"influxdb-http/name": "metrics-http", "influxdb-udp/name": "metrics-udp", "traffic-control/name": "limit-lab",
				"config/s3/id": "s3-lab", "s3-endpoint-id": "s3-lab", "openid/realm": "openid-lab", "plugins/id": "dns-lab", "media-pool/name": testenv.TapePool,
				"drive": testenv.TapeDrive, "uuid": tapes.Answer[0].Uuid,
			},
			Options: map[string]string{
				"backup-type": "vm", "backup-id": "100", "backup-time": strconv.Itoa(backupTime),
				"file-name": "index.json.blob", "cf": "AVERAGE", "timeframe": "hour", "name": "proxmox-backup-server",
				"filepath": base64Path("/root.pxar.didx"), "start-time": strconv.Itoa(history.Answer[0].StartTime),
			},
		},
		Cases: map[string]sweep.Case{
			"GetAdminDatastoreByStorePxarFileDownload": {Options: map[string]any{"BackupType": "vm", "BackupId": "100", "BackupTime": backupTime, "Filepath": archive.Answer[0].Filepath}},
			"GetAdminDatastoreByStoreActiveOperations": {MayBeEmpty: "the live tests run side by side, so another may be reading the datastore just then"},

			"GetConfigRemoteByNameScan":                  {Status: http.StatusInternalServerError, Why: "the remote " + notThere},
			"GetConfigRemoteByNameScanByStoreGroups":     {Status: http.StatusInternalServerError, Why: "the remote " + notThere},
			"GetConfigRemoteByNameScanByStoreNamespaces": {Status: http.StatusInternalServerError, Why: "the remote " + notThere},
			"GetConfigS3ByIdListBuckets":                 {Status: http.StatusBadRequest, Why: "the S3 endpoint " + notThere},

			"GetConfigAccessAd":          {Empty: noDirectory},
			"GetConfigAccessAdByRealm":   {Skip: noDirectory},
			"GetConfigAccessLdap":        {Empty: noDirectory},
			"GetConfigAccessLdapByRealm": {Skip: noDirectory},
			"GetConfigAcmeAccount":       {Empty: noACME},
			"GetConfigAcmeAccountByName": {Skip: noACME},

			"GetNodes":            {Status: http.StatusForbidden, Why: rootOnly},
			"GetTapeScanChangers": {Status: http.StatusForbidden, Why: rootOnly},
			"GetTapeScanDrives":   {Status: http.StatusForbidden, Why: rootOnly},

			"GetNodesByNodeAptChangelog":          {Status: http.StatusBadRequest, Why: noInternet, Sometimes: true},
			"GetNodesByNodeAptInstalledChangelog": {Status: http.StatusNotFound, Why: "the test server's image leaves out the packages' changelogs"},
			"GetNodesByNodeAptUpdate":             {MayBeEmpty: noUpdate},
			"GetNodesByNodeAptUpdateChangelogs":   {MayBeEmpty: noUpdate},

			"GetNodesByNodeDisksDirectory":         {Empty: noDisk},
			"GetNodesByNodeDisksSmart":             {Skip: noDisk},
			"GetNodesByNodeDisksZfs":               {Status: http.StatusBadRequest, Why: "the test server has no ZFS"},
			"GetNodesByNodeDisksZfsByName":         {Skip: "the test server has no ZFS"},
			"GetNodesByNodeJournal":                {Empty: noSystemd},
			"GetNodesByNodeServices":               {Empty: noSystemd},
			"GetNodesByNodeServicesByServiceState": {Status: http.StatusBadRequest, Why: noSystemd},
			"GetNodesByNodeVncwebsocket":           {Skip: "it is the server's shell, over a websocket a ticket opens"},
			// emulated, each of a process's threads says it started at a different time, so the server now and then takes its own task for another's
			"GetNodesByNodeTasksByUpidStatus": {Status: http.StatusBadRequest, Why: "the server runs emulated on an Arm machine, and there now and then refuses its own task", Sometimes: true},

			"GetBackup":                          {Skip: upgrade},
			"GetBackupUpgrade":                   {Skip: upgrade},
			"GetBackupUpgradePrevious":           {Skip: upgrade},
			"GetBackupUpgradePreviousBackupTime": {Skip: upgrade},
			"GetReader":                          {Skip: upgrade},
			"GetReaderUpgrade":                   {Skip: upgrade},
			"GetReaderUpgradeChunk":              {Skip: upgrade},
			"GetReaderUpgradeDownload":           {Skip: upgrade},
			"GetReaderUpgradeSpeedtest":          {Skip: upgrade},

			"GetConfigChanger":                         {Empty: noRealTape},
			"GetConfigChangerByName":                   {Skip: noRealTape},
			"GetConfigDrive":                           {Empty: noRealTape},
			"GetConfigDriveByName":                     {Skip: noRealTape},
			"GetTapeChanger":                           {Empty: noRealTape},
			"GetTapeChangerByName":                     {Skip: noRealTape},
			"GetTapeChangerByNameStatus":               {Skip: noRealTape},
			"GetTapeDrive":                             {Empty: noRealTape},
			"GetTapeDriveByDriveCartridgeMemory":       {Status: http.StatusBadRequest, Why: virtualTape},
			"GetTapeDriveByDriveStatus":                {Status: http.StatusBadRequest, Why: virtualTape},
			"GetTapeDriveByDriveVolumeStatistics":      {Status: http.StatusBadRequest, Why: virtualTape},
			"GetTapeDriveByDriveReadLabel":             {Status: http.StatusBadRequest, Why: "no tape is in the drive while the sweep reads"},
			"GetConfigTapeBackupJob":                   {Empty: noTapeJob},
			"GetConfigTapeBackupJobById":               {Skip: noTapeJob},
			"GetTapeBackup":                            {Empty: noTapeJob},
			"GetConfigTapeEncryptionKeys":              {Empty: noTapeKey},
			"GetConfigTapeEncryptionKeysByFingerprint": {Skip: noTapeKey},
			"GetTapeMediaContent":                      {Empty: noTapeData},
			"GetTapeMediaMediaSets":                    {Empty: noTapeData},
			"GetTapeMediaListByUuidStatus":             {Status: http.StatusForbidden, Why: rootOnly},
			"GetTapeMediaDestroy":                      {Status: http.StatusBadRequest, Why: "it forgets the tape it is given, and the sweep gives none"},
		},
	}.Run(t)
}

// base64Path is a place in a backup's catalog as the server takes one.
func base64Path(path string) string {
	return base64.StdEncoding.EncodeToString([]byte(path))
}
