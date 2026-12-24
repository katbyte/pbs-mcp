# What Proxmox Backup Server says about its API, and what it leaves out

`pbs-apidoc-<version>.json` is the server's own description of its API: the `apiSchema` of the `apidoc.js` that the release's `proxmox-backup-docs` package ships for its API viewer, as JSON. The test server is pinned to the same release.

| | |
|---|---|
| `pbs-apidoc-4.2.16.json` | Proxmox Backup Server 4.2.16: 374 calls |
| `pbs-4.2.16/` | the same, imported into pandorest's definitions, which `sdk/pbs` is generated from |
| `pbs-answers-4.2.16.json` | what a server was heard to answer: field names and kinds only |

None holds anything of the server it was taken from: no names, addresses or settings, only the API's shape.

## What the server answers

Some answers the description leaves untyped. The live read sweep notes what each held, and the import types it from that. For a new release, run `make testacc-sdk`, then `make generate` again.

## Where the description is wrong

Each is a workaround in `sdk/pandorest/workarounds`, named below. Its unit test fails once the description is fixed, so the workaround can go; the live test beside it in `acceptance/pbs/workarounds_test.go` holds that a real server still answers this way.

| workaround | what the server does | live test |
|---|---|---|
| `pbs-snapshot-files` | a backup's files are records, name, encryption and size, not the names the description says | `TestSnapshotFilesAreRecords` |
| `pbs-task-log` | a task's log is its lines, with how many there are beside them; it is declared to answer nothing | `TestTaskLogLines` |
| `pbs-node-fields` | the DNS settings and network interfaces answer fields the description leaves out | `TestNodeFields` |
| `pbs-apt-digest` | a package source's digest is 32 numbers, not text | `TestAptDigest` |
| `pbs-downloads` | the downloads answer a file as it is, not JSON | `TestDownloads` |
| `pbs-job-runs` | running a verify, prune or sync job answers the task it started; it is declared to answer nothing | `TestJobRuns` |
| `pbs-job-depth` | a job's `max-depth` is left out when the job reaches every namespace below its own, and is 0 when it reaches none | `TestJobDepth` |
| `pbs-task-starts` | making a datastore, a one-off copy, a tape job run, an ACME call or a service action answers the task it started; each is declared to answer nothing | `TestTaskStarts` |
| `pbs-namespace-removed` | removing a namespace answers how many groups and backups went with it; it is declared to answer nothing | `TestNamespaceRemoved` |
| `pbs-key-made` | making an encryption key answers the key itself, as a key file; it is declared to answer nothing | `TestKeyMade` |
| `pbs-backup-log` | a backup's log is sent as the body, with which backup in the address; it is declared as a JSON body, so no log could be sent | `TestBackupsAreLookedAfter` |

## What else a real server does

Each was seen on a real server and is held by a live test or the tools that rely on it.

- **The node is always `localhost`**, whatever the server is called. A task's ID carries the real host name.
- **A job's worker ID is not one shape.** A prune job's is the datastore alone, a verify job's `store:job`, a backup's `store:vm/100` with no namespace, and a sync job's `remote:remote-store:store:namespace:job`, with `-` for a copy within the server.
- **Sync jobs are listed one way unless asked.** `GET /admin/sync` lists only those that pull, its default; `sync-direction=all` lists those that push too.
- **A task's count is not one.** The task list's `total` is how many it read past `start`, plus one when there are more; asking with `limit=0` gives every task in the window.
- **A task log counts from 1.**
- **A task can end `unknown`**, when the server lost track of it.
- **Ending a task that has already ended answers OK**, as protecting a backup does, with nothing.
- **A datastore offline for maintenance** answers its usage with an error, `datastore 'parked' is unavailable: offline maintenance mode`, and no sizes. One never garbage collected has no task ID.
- **Refusals are plain**: `authentication failed` for a token the server does not know, and `permission check failed` for one that may not. Running a job the token may not run is refused as a bad request instead, `missing permissions 'Datastore.Verify' on '/datastore/backups/lab'`; the client words both the same.
- **A switch that is on is often left out.** A user, a token or a second factor that is enabled, and a verify job that skips what was verified, answer nothing for it. The SDK holds these by pointer, so left out reads apart from off.
- **Making a datastore is a task**, and so is removing one; the answer is the task's ID.
- **Some calls are root's alone**, whatever a token's role: changing the network or the WebAuthn settings, and finding tape drives. Adding or removing a second factor and setting a password need the user's own password.
- **In Docker, the DNS settings cannot be changed**: the server's write of `/etc/resolv.conf` is refused, `Device or resource busy`. No systemd runs there either, so a service cannot be started or stopped.
- **A virtual tape drive** is taken only by hand, in the tape settings, and is not listed with the drives. It loads any label asked for, does only a quick erase, and cannot encrypt: a backup to a pool with a key ends `encryption is not implemented`. Its inventory fails while any tape in it is blank, waiting on the drive it holds itself: `Unable to acquire lock`.
- **Refreshing a datastore from S3 when it is not on S3** starts a task that fails, `not backed by S3`, and leaves the datastore in maintenance, `s3-refresh`, until that is cleared by hand. No tool asks for it.
- **A local copy stays between datastores.** A pull with no remote into the datastore it reads from is refused, even into another namespace.
- **Under emulation, a server loses track of its own tasks**: it calls a running task unknown, answers `upid does not belong to this process` when asked where one stands, and answers OK to a stop it never passes on, so a backup runs to its end. It reads a start time per thread where a native server reads one per process. See [Development](../docs/development.md#where-it-runs).
