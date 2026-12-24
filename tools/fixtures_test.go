package tools

import (
	"testing"

	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// What the stand-in server answers, as the test server answers the same calls, with made-up names.
const (
	versionAnswer = `{"version":"4.2","release":"16","repoid":"0123abcd"}`
	// a token that may see backups, the server and the other servers, and change nothing
	readerPermissions = `{"/":{"Datastore.Audit":true,"Sys.Audit":true},"/access":{"Sys.Audit":true},"/remote":{"Remote.Audit":true},"/datastore":{"Datastore.Audit":true,"Datastore.Backup":false}}`
	nodeStatus        = `{"cpu":0.02,"cpuinfo":{"cpus":4,"model":"QEMU Virtual CPU version 2.5+","sockets":1},"info":{"fingerprint":"ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89"},"kversion":"Linux 6.8.12-4-pve","memory":{"free":6442450944,"total":8589934592,"used":2147483648},"root":{"avail":85274583040,"total":105087164416,"used":14427201536},"uptime":90061}`
	subscription      = `{"status":"notfound","message":"There is no subscription key","serverid":"0123456789ABCDEF0123456789ABCDEF","url":"https://www.proxmox.com/en/proxmox-backup-server/pricing"}`

	// four datastores: one in use, one read-only and one offline for maintenance, and one with no backups
	datastoresAnswer = `[{"backend-type":"filesystem","comment":null,"maintenance":"offline","mount-status":"nonremovable","store":"parked"},{"backend-type":"filesystem","comment":null,"maintenance":"read-only,message=moving disks","mount-status":"nonremovable","store":"spare"},{"backend-type":"filesystem","comment":"copies","mount-status":"nonremovable","store":"archive"},{"backend-type":"filesystem","comment":"every guest","mount-status":"nonremovable","store":"backups"}]`
	usageAnswer      = `[{"avail":85274583040,"backend-type":"filesystem","mount-status":"nonremovable","store":"archive","total":105087164416,"used":19812581376,"estimated-full-date":1797000000},{"backend-type":"filesystem","error":"datastore 'parked' is unavailable: offline maintenance mode: ","mount-status":"nonremovable","store":"parked"},{"avail":5254258688,"backend-type":"filesystem","mount-status":"nonremovable","store":"backups","total":105087164416,"used":99832905728,"estimated-full-date":4070919600},{"avail":85274583040,"backend-type":"filesystem","mount-status":"nonremovable","store":"spare","total":105087164416,"used":19812581376,"estimated-full-date":0}]`

	// a verify job's task, as the server names it, and a backup's
	verifyUPID = `UPID:pbs-test:00000001:0D0918F9:00000017:6B2B025D:verificationjob:backups\x3averify\x2dlab:admin@pbs!mcp:`
	backupUPID = `UPID:pbs-test:00000001:0D0918F9:00000011:6B2708B2:backup:backups\x3avm/100:writer@pbs!backup:`
	failedUPID = `UPID:pbs-test:00000001:0D0918F9:00000012:6B29C6E0:backup:backups\x3avm/102:writer@pbs!backup:`
	// the task list, newest first: a verify still running, a backup that failed and one that worked
	tasksAnswer = `[{"upid":"` + verifyJSON + `","node":"localhost","pid":1,"pstart":218700025,"starttime":1797980765,"worker_type":"verificationjob","worker_id":"backups:verify-lab","user":"admin@pbs!mcp"},{"upid":"` + failedJSON + `","node":"localhost","pid":1,"pstart":218700025,"starttime":1797900000,"endtime":1797900030,"status":"connection error: not connected","worker_type":"backup","worker_id":"backups:vm/102","user":"writer@pbs!backup"},{"upid":"` + backupJSON + `","node":"localhost","pid":1,"pstart":218700025,"starttime":1797720242,"endtime":1797720250,"status":"OK","worker_type":"backup","worker_id":"backups:vm/100","user":"writer@pbs!backup"}]`
	verifyJSON  = `UPID:pbs-test:00000001:0D0918F9:00000017:6B2B025D:verificationjob:backups\\x3averify\\x2dlab:admin@pbs!mcp:`
	failedJSON  = `UPID:pbs-test:00000001:0D0918F9:00000012:6B29C6E0:backup:backups\\x3avm/102:writer@pbs!backup:`
	backupJSON  = `UPID:pbs-test:00000001:0D0918F9:00000011:6B2708B2:backup:backups\\x3avm/100:writer@pbs!backup:`

	// the backups in the lab namespace: vm/100 twice, the older one found damaged, and ct/200 once, protected and encrypted
	snapshotsAnswer = `[{"backup-type":"vm","backup-id":"100","backup-time":1797720242,"comment":"lab-web","owner":"writer@pbs!backup","protected":false,"size":4194304,"verification":{"state":"ok","upid":"` + verifyJSON + `"},"files":[{"filename":"index.json.blob","crypt-mode":"none","size":512},{"filename":"drive-scsi0.img.fidx","crypt-mode":"none","size":4194304}]},{"backup-type":"vm","backup-id":"100","backup-time":1797000000,"owner":"writer@pbs!backup","protected":false,"size":4194304,"verification":{"state":"failed","upid":"` + verifyJSON + `"},"files":[{"filename":"index.json.blob","crypt-mode":"none","size":512}]},{"backup-type":"ct","backup-id":"200","backup-time":1797900000,"owner":"writer@pbs!backup","protected":true,"size":1048576,"files":[{"filename":"root.pxar.didx","crypt-mode":"encrypt","size":1048576}]}]`
)

// standIn is a server that answers the calls server_info makes as the test server answers its reader token.
func standIn(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /version", versionAnswer)
	srv.Answer("GET /access/permissions", readerPermissions)
	srv.Answer("GET /nodes/localhost/status", nodeStatus)
	srv.Answer("GET /nodes/localhost/subscription", subscription)

	return srv
}

// The jobs as the test server lists them: a garbage collection per datastore, two verify jobs, two prune jobs and two sync jobs, one from another
// server that cannot be reached.
const (
	gcAnswer     = `[{"disk-bytes":0,"disk-chunks":0,"index-data-bytes":0,"index-file-count":0,"pending-bytes":0,"pending-chunks":0,"removed-bad":0,"removed-bytes":0,"removed-chunks":0,"still-bad":0,"store":"spare","upid":null},{"disk-bytes":921204,"index-data-bytes":9212040,"last-run-endtime":1797979480,"last-run-state":"WARNINGS: 2","next-run":1797984000,"pending-bytes":2048,"removed-bytes":4096,"schedule":"daily","still-bad":0,"duration":4,"store":"backups","upid":"` + gcJSON + `"}]`
	gcJSON       = `UPID:pbs-test:00000001:0D082F4B:00000013:6B2AFD54:garbage_collection:backups:root@pam:`
	verifyAnswer = `[{"id":"verify-lab","last-run-endtime":1797980765,"last-run-state":"OK","last-run-upid":"` + verifyJSON + `","ns":"lab","store":"backups","max-depth":0},{"id":"verify-all","ignore-verified":true,"outdated-after":30,"last-run-endtime":1797979469,"last-run-state":"verification failed - please check the log for details","last-run-upid":"` + verifyJSON + `","next-run":4070919600,"schedule":"2099-01-01 03:00","store":"backups"}]`
	pruneAnswer  = `[{"disable":true,"id":"prune-archive","keep-last":1,"schedule":"weekly","store":"archive"},{"id":"prune-daily","keep-last":3,"keep-daily":7,"last-run-endtime":1797980765,"last-run-state":"OK","last-run-upid":"` + backupJSON + `","next-run":1797984000,"schedule":"daily","store":"backups","ns":"lab","max-depth":1}]`
	syncAnswer   = `[{"group-filter":["group:ct/200"],"id":"copy-to-archive","last-run-endtime":1797980400,"last-run-state":"OK","last-run-upid":"` + backupJSON + `","next-run":1797984000,"remote-store":"backups","schedule":"hourly","store":"archive"},{"id":"copy-offsite","last-run-endtime":1797980400,"last-run-state":"client error (Connect)","last-run-upid":"` + backupJSON + `","next-run":1797984000,"remote":"offsite","remote-store":"backups","remove-vanished":true,"schedule":"hourly","store":"archive"}]`
	remoteAnswer = `[{"auth-id":"sync@pbs","host":"offsite.example.net","name":"offsite","port":8007,"fingerprint":"ab:cd","comment":"the other building"}]`
)

// withJobs is a server that lists the jobs.
func withJobs(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /admin/gc", gcAnswer)
	srv.Answer("GET /admin/verify", verifyAnswer)
	srv.Answer("GET /admin/prune", pruneAnswer)
	srv.Answer("GET /admin/sync", syncAnswer)
	srv.Answer("GET /config/remote", remoteAnswer)

	return srv
}
