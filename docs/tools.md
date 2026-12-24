# Tools

pbs-mcp has 163 tools: 68 that read, 69 that write and 26 that delete. Each is named for what it acts on, then what it does: `datastore_list`, `prune_job_run`, `audit_space`.

A session only reads until it is told it may do more. Tools that write load with `--enable-write`, and tools that delete only with `--enable-delete` as well. `--ask` beside them has each call of one wait for the person at the client to say yes. A delete still removes nothing without `confirm: true`, and answers what would go. Every write takes `dry_run`.

`pbs-mcp tools` lists what the flags given would load, and needs no server. This page is written from the tools themselves by `go test ./cli/ -run TestTheToolsPageIsWhatIsRegistered -update`, and that test fails while it is out of date.

## Toolsets

**The default is `core` and `audit`: 10 tools that read, about 1,600 tokens.** Every tool's description takes room in a client's context before anyone asks a question, so `--toolsets` loads only the sets a session needs, and `core` always comes along.

| toolset | tools | with core | ~tokens with core |
|---|---|---|---|
| [`core`](#core) | 5 | 5 | 800 |
| [`audit`](#audit) | 5 | 10 | 1,600 |
| [`backups`](#backups) | 15 | 20 | 5,200 |
| [`datastores`](#datastores) | 9 | 14 | 6,000 |
| [`jobs`](#jobs) | 36 | 41 | 10,500 |
| [`access`](#access) | 22 | 27 | 7,400 |
| [`notifications`](#notifications) | 11 | 16 | 4,900 |
| [`system`](#system) | 34 | 39 | 7,900 |
| [`tape`](#tape) | 26 | 31 | 7,100 |
| `all` | 163 | 163 | 44,800 |

Tokens are what the model sees: each tool's name, description and inputs, measured over a real `tools/list` at four bytes a token, with every tool in the set loaded. A session that only reads loads fewer.

`--toolsets` also takes a family, every tool whose name starts with it: `task`, `backup`, `prune`, `sync` and so on. `--allow-tools` adds single tools by name and `--deny-tools` takes them away.

## core

| tool | needs | what it does |
|---|---|---|
| `server_info` | nothing | Check the server answers and say what it is: its Proxmox Backup Server version, its certificate's fingerprint, its hardware, how long it has been up, and what the API token may do. |
| `datastore_list` | nothing | List the datastores, where backups are kept: how full each is and when it will be full at the rate it fills, whether it is in maintenance, and why its space cannot be read when it cannot. |
| `task_list` | nothing | List what the server did and is doing, newest first: backups and restores, garbage collections, verifies, prunes and copies, each with who started it, when, and how it ended. |
| `task_get` | nothing | Say where one task stands: whether it is running or how it ended, when it started and ended, and the last lines of its log, which say why it failed when it did. |
| `task_log` | nothing | Read a task's log, a page of lines at a time from the first: what a backup, verify, prune, copy or garbage collection did, step by step, and where it went wrong. |

## audit

| tool | needs | what it does |
|---|---|---|
| `audit_all` | nothing | Run every audit at its usual limits and say what is wrong with the server's backups, the gravest first: each finding names the audit that found it, and each audit is counted by severity. |
| `audit_space` | nothing | Find the datastores that cannot take the next backup, or soon will not: one nearly full or filling up fast, one whose space cannot be read, one in maintenance, and a removable one not plugged in. |
| `audit_jobs` | nothing | Find what the server does on a schedule that is not getting done: a garbage collection, verify, prune or sync job whose last run failed or was lost, damaged data backups still use, a datastore no verify job checks or no prune job keeps in hand, and jobs switched off or with no schedule. |
| `audit_backups` | nothing | Find the backups that would let a restore down: backups a verify found damaged, the gravest when it is a group's newest, and groups whose newest backup is old, whose backups have stopped. |
| `audit_tasks` | nothing | Find what the server was asked to do that did not get done, such as a backup or a restore whose last try failed or was lost, and tasks that have run for over a day. |

## backups

| tool | needs | what it does |
|---|---|---|
| `namespace_list` | nothing | List the namespaces in a datastore: places inside it that hold backups apart from the rest, such as one per cluster or per tenant, at any depth. |
| `namespace_create` | `--enable-write` | Make a namespace in a datastore: a folder of its own for backups, so one datastore can keep apart those of several clusters or hosts, which a token may then be given alone. |
| `namespace_move` | `--enable-write` | Move a namespace, with every namespace and backup under it, to another place in the same datastore: to rename it, or to put it under another. |
| `namespace_delete` | `--enable-delete` | Remove a namespace from a datastore, with every namespace under it. |
| `backup_group_list` | nothing | List the backup groups in a datastore, or in one namespace of it: a group is one guest's or host's backups, with how many it holds, when the newest was taken, and who made them. |
| `backup_group_update` | `--enable-write` | Change a backup group: give it a new owner, which alone may add backups to it, such as the token of the backup client that now backs the guest up; or move it to another namespace in the same datastore. |
| `backup_group_delete` | `--enable-delete` | Remove a backup group: every backup of a guest or a host in one place, for good. |
| `backup_notes_get` | nothing | Read the notes of a backup group, or of one backup: whatever whoever made or kept it wrote, such as what the guest is or why a backup is kept. |
| `backup_notes_set` | `--enable-write` | Write the notes of a backup group, or of one backup, in place of those there are: what the guest is, or why a backup is kept. |
| `backup_snapshot_list` | nothing | List the backups in a datastore, or in one namespace of it, newest first: each one's size, whether the last verify found it good, whether it is protected from pruning, and whether it is encrypted. |
| `backup_snapshot_files` | nothing | List what a backup holds: its own files, a disk image or archive each; or, with path, what is inside its file archives, folder by folder, as a restore would find it. |
| `backup_snapshot_protect` | `--enable-write` | Protect a backup, so that no prune removes it and it cannot be removed until it is unprotected: one to keep past its group's rules, such as the last before a change. |
| `backup_snapshot_delete` | `--enable-delete` | Remove a backup for good: what it held can no longer be restored from it. |
| `backup_prune` | `--enable-delete` | Prune once by hand, by keep rules given here: one backup group, or every group in a datastore or a namespace and those under it. |
| `backup_verify` | `--enable-write` | Verify backups once by hand: read every chunk of each and check it against its checksum, so a backup that could not be restored is found before it is needed. |

## datastores

| tool | needs | what it does |
|---|---|---|
| `datastore_create` | `--enable-write` | Make a datastore: a folder on the server that keeps backups, with its schedules for garbage collection and pruning and its keep rules. |
| `datastore_delete` | `--enable-delete` | Remove a datastore: its settings, and the jobs that use it unless keep_jobs. |
| `datastore_get` | nothing | Read a datastore's settings, by the server's names for them, as datastore_update takes them. |
| `datastore_update` | `--enable-write` | Change a datastore's settings: only those given change, and unset puts others back to their defaults. |
| `s3_endpoint_list` | nothing | List every S3 endpoint, with its settings. |
| `s3_endpoint_get` | nothing | Read an S3 endpoint's settings, by the server's names for them, as s3_endpoint_update takes them. |
| `s3_endpoint_create` | `--enable-write` | Make an S3 endpoint. |
| `s3_endpoint_update` | `--enable-write` | Change an S3 endpoint's settings: only those given change, and unset puts others back to their defaults. |
| `s3_endpoint_delete` | `--enable-delete` | Remove an S3 endpoint. |

## jobs

| tool | needs | what it does |
|---|---|---|
| `gc_job_list` | nothing | List each datastore's garbage collection, which frees the space of data no backup uses any more: when it runs, how its last run went, how much it freed and how much waits for the next, and how much the datastore's backups share. |
| `verify_job_list` | nothing | List the verify jobs, which read backups back to check they can still be restored whole: where each looks, when it runs, and how its last run went. |
| `prune_job_list` | nothing | List the prune jobs, which remove the backups their rules no longer keep: where each reaches, how many of each group it keeps by hour, day, week, month and year, when it runs, and how its last run went. |
| `sync_job_list` | nothing | List the sync jobs, which copy backups from another datastore or server, or push them to one: which way each copies, from where to where, what it copies, when it runs, and how its last run went. |
| `remote_list` | nothing | List the other Proxmox Backup Servers this one copies backups from or to: each one's address, who this server signs in as, and the certificate it must show. |
| `gc_run` | `--enable-write` | Run a datastore's garbage collection now, as it runs on its schedule: it frees the space of data no backup uses any more, such as after a prune or a backup removed. |
| `verify_job_run` | `--enable-write` | Run a verify job now, as it runs on its schedule: it reads the backups it reaches back to check each can still be restored whole, and marks each as found good or bad. |
| `prune_job_run` | `--enable-write` | Run a prune job now, as it runs on its schedule: it removes, for good, every backup it reaches that its rules no longer keep and that is not protected. |
| `sync_job_run` | `--enable-write` | Run a sync job now, as it runs on its schedule: it copies the backups it is set to from one datastore or server to the other. |
| `datastore_sync` | `--enable-write` | Copy backups once by hand between a datastore here and another: pull them in from a remote server, or another datastore here; or push them out to a remote. |
| `task_stop` | `--enable-write` | Stop a running task: a backup, restore, verify, prune, copy or garbage collection. |
| `encryption_key_list` | nothing | List the keys the server encrypts backups with as it pushes them to another server, and decrypts them with as it pulls them back: each one's fingerprint, whether it is archived, and the sync jobs that use it. |
| `encryption_key_create` | `--enable-write` | Make a key for the server to encrypt backups with as it pushes them to another server, or give it one made elsewhere with key_file. |
| `encryption_key_archive` | `--enable-write` | Archive one of the server's encryption keys: it is kept to decrypt what it encrypted, and encrypts nothing more. |
| `encryption_key_delete` | `--enable-delete` | Remove one of the server's archived encryption keys. |
| `verify_job_get` | nothing | Read a verify job's settings, by the server's names for them, as verify_job_update takes them. |
| `verify_job_create` | `--enable-write` | Make a verify job. |
| `verify_job_update` | `--enable-write` | Change a verify job's settings: only those given change, and unset puts others back to their defaults. |
| `verify_job_delete` | `--enable-delete` | Remove a verify job. |
| `prune_job_get` | nothing | Read a prune job's settings, by the server's names for them, as prune_job_update takes them. |
| `prune_job_create` | `--enable-write` | Make a prune job. |
| `prune_job_update` | `--enable-write` | Change a prune job's settings: only those given change, and unset puts others back to their defaults. |
| `prune_job_delete` | `--enable-delete` | Remove a prune job. |
| `sync_job_get` | nothing | Read a sync job's settings, by the server's names for them, as sync_job_update takes them. |
| `sync_job_create` | `--enable-write` | Make a sync job. |
| `sync_job_update` | `--enable-write` | Change a sync job's settings: only those given change, and unset puts others back to their defaults. |
| `sync_job_delete` | `--enable-delete` | Remove a sync job. |
| `remote_get` | nothing | Read a remote's settings, by the server's names for them, as remote_update takes them. |
| `remote_create` | `--enable-write` | Make a remote. |
| `remote_update` | `--enable-write` | Change a remote's settings: only those given change, and unset puts others back to their defaults. |
| `remote_delete` | `--enable-delete` | Remove a remote. |
| `traffic_control_list` | nothing | List every traffic control rule, with its settings. |
| `traffic_control_get` | nothing | Read a traffic control rule's settings, by the server's names for them, as traffic_control_update takes them. |
| `traffic_control_create` | `--enable-write` | Make a traffic control rule. |
| `traffic_control_update` | `--enable-write` | Change a traffic control rule's settings: only those given change, and unset puts others back to their defaults. |
| `traffic_control_delete` | `--enable-delete` | Remove a traffic control rule. |

## access

| tool | needs | what it does |
|---|---|---|
| `token_list` | nothing | List the API tokens, every user's or one's: each with whether it signs in, when it stops, and what it is for. |
| `token_create` | `--enable-write` | Make an API token for a user. |
| `token_update` | `--enable-write` | Change an API token: its comment, whether it signs in, when it stops, or, with regenerate, its secret, which the old one then no longer signs in with. |
| `token_delete` | `--enable-delete` | Remove an API token, and with it every role the acl grants it: whatever signs in with it is refused from then on. |
| `backup_token_create` | `--enable-write` | Make what a backup client, such as a Proxmox VE storage, signs in with to back up into one datastore or a namespace in it: the user when it is not there, its API token, and a role on that place for both. |
| `acl_list` | nothing | List who may do what where: each role granted to a user, token or group on a path, and whether it applies below the path too. |
| `acl_grant` | `--enable-write` | Grant a user, token or group a role on a path, such as DatastoreBackup on /datastore/backups/pve for a Proxmox VE's token. |
| `acl_revoke` | `--enable-write` | Take a role on a path away from a user, token or group. |
| `role_list` | nothing | List the roles acl_grant grants, each with the privileges it allows. |
| `permission_list` | nothing | Say what a user or token may do, path by path, as the server works it out from the acl: for a token, only what both it and its user are granted. |
| `tfa_list` | nothing | List who signs in with a second factor, such as an app's codes, a security key or one-off recovery codes, and who is locked out by too many wrong ones. |
| `user_unlock` | `--enable-write` | Let a user sign in with their second factor again after too many wrong codes locked them out. |
| `user_list` | nothing | List every user, with its settings. |
| `user_get` | nothing | Read a user's settings, by the server's names for them, as user_update takes them. |
| `user_create` | `--enable-write` | Make a user. |
| `user_update` | `--enable-write` | Change a user's settings: only those given change, and unset puts others back to their defaults. |
| `user_delete` | `--enable-delete` | Remove a user. |
| `realm_list` | nothing | List every realm, with its settings. |
| `realm_get` | nothing | Read a realm's settings, by the server's names for them, as realm_update takes them. |
| `realm_create` | `--enable-write` | Make a realm. |
| `realm_update` | `--enable-write` | Change a realm's settings: only those given change, and unset puts others back to their defaults. |
| `realm_delete` | `--enable-delete` | Remove a realm. |

## notifications

| tool | needs | what it does |
|---|---|---|
| `notification_target_test` | `--enable-write` | Send a test notification to one of the server's notification targets, such as a mail address, a Gotify server or a webhook, to see that word of a job reaches it. |
| `notification_target_list` | nothing | List every notification target, with its settings. |
| `notification_target_get` | nothing | Read a notification target's settings, by the server's names for them, as notification_target_update takes them. |
| `notification_target_create` | `--enable-write` | Make a notification target. |
| `notification_target_update` | `--enable-write` | Change a notification target's settings: only those given change, and unset puts others back to their defaults. |
| `notification_target_delete` | `--enable-delete` | Remove a notification target. |
| `notification_matcher_list` | nothing | List every notification matcher, with its settings. |
| `notification_matcher_get` | nothing | Read a notification matcher's settings, by the server's names for them, as notification_matcher_update takes them. |
| `notification_matcher_create` | `--enable-write` | Make a notification matcher. |
| `notification_matcher_update` | `--enable-write` | Change a notification matcher's settings: only those given change, and unset puts others back to their defaults. |
| `notification_matcher_delete` | `--enable-delete` | Remove a notification matcher. |

## system

| tool | needs | what it does |
|---|---|---|
| `server_log` | nothing | Read the server's system log: what its services and the machine said, line by line, oldest first. |
| `server_access_log` | nothing | List who asked the server's API for what, newest first: each request's time, user or token, address, path and answer. |
| `server_report` | nothing | Read the server's system report, as Proxmox support asks for: its versions, settings files, datastores, disks, network and what its main commands answer, in one long text. |
| `server_stats` | nothing | Say how busy the server has been over the last hour, day, week, month, year or decade: its processors, memory, network and system disk, as points in time. |
| `network_list` | nothing | List the server's network interfaces: each with its addresses, gateway, whether it is up, and for a bridge or bond what is in it. |
| `disk_list` | nothing | List the server's disks: each one's size, model, what is on it, and what its own health checks say, so a failing disk is found before it takes a datastore with it. |
| `service_list` | nothing | List the services the server runs, such as its API and its proxy, the clock and the mail service: whether each is running and starts with the server. |
| `service_control` | `--enable-write` | Start, stop, restart or reload one of the server's services. |
| `apt_list` | nothing | List the server's packages: the Proxmox ones and their versions, or with updates, what an upgrade would bring as of the last apt_refresh. |
| `apt_refresh` | `--enable-write` | Fetch the server's package lists afresh from where its repositories point, so apt_list with updates says what an upgrade would bring. |
| `apt_repository_list` | nothing | List where the server's packages come from: each repository in its package sources, whether it is enabled, and which of Proxmox's own (enterprise, no-subscription, test) are set up. |
| `apt_repository_add` | `--enable-write` | Set up one of Proxmox's own repositories for the server's packages, by its handle as apt_repository_list gives it: enterprise, no-subscription or test. |
| `apt_repository_set` | `--enable-write` | Enable or disable one repository of the server's package sources, by its file and place in it as apt_repository_list gives them: to stop fetching from the enterprise repository without a subscription, say. |
| `certificate_list` | nothing | List the server's certificates: what each is good for, who signed it, when it runs out, and its fingerprint, which a backup client takes to trust the server. |
| `certificate_upload` | `--enable-write` | Give the server a certificate of its own, such as one a company's certificate authority signed, in place of the one it has. |
| `certificate_delete` | `--enable-delete` | Remove the server's own certificate, uploaded or from ACME, so it makes itself a new one it signs itself. |
| `subscription_set` | `--enable-write` | Give the server a subscription key, which Proxmox's servers check, so it may use the enterprise repository. |
| `subscription_delete` | `--enable-delete` | Remove the server's subscription key, so it may no longer use the enterprise repository, to move the key to another server, say. |
| `metrics_server_list` | nothing | List every metrics server, with its settings. |
| `metrics_server_get` | nothing | Read a metrics server's settings, by the server's names for them, as metrics_server_update takes them. |
| `metrics_server_create` | `--enable-write` | Make a metrics server. |
| `metrics_server_update` | `--enable-write` | Change a metrics server's settings: only those given change, and unset puts others back to their defaults. |
| `metrics_server_delete` | `--enable-delete` | Remove a metrics server. |
| `acme_plugin_list` | nothing | List every ACME plugin, with its settings. |
| `acme_plugin_get` | nothing | Read an ACME plugin's settings, by the server's names for them, as acme_plugin_update takes them. |
| `acme_plugin_create` | `--enable-write` | Make an ACME plugin. |
| `acme_plugin_update` | `--enable-write` | Change an ACME plugin's settings: only those given change, and unset puts others back to their defaults. |
| `acme_plugin_delete` | `--enable-delete` | Remove an ACME plugin. |
| `server_config_get` | nothing | Read the settings of the server, by the server's names for them, as server_config_update takes them. |
| `server_config_update` | `--enable-write` | Change the settings of the server: only those given change, and unset puts others back to their defaults. |
| `dns_get` | nothing | Read the settings of the DNS, by the server's names for them, as dns_update takes them. |
| `dns_update` | `--enable-write` | Change the settings of the DNS: only those given change, and unset puts others back to their defaults. |
| `time_get` | nothing | Read the settings of the clock, by the server's names for them, as time_update takes them. |
| `time_update` | `--enable-write` | Change the settings of the clock: only those given change, and unset puts others back to their defaults. |

## tape

| tool | needs | what it does |
|---|---|---|
| `tape_drive_list` | nothing | List the server's tape drives and the changers that load them: each one's device, model, and what it is busy with. |
| `tape_media_list` | nothing | List the tapes the server knows: each one's pool, whether it is writable or full, where it is, which media set it holds, and whether its media set may be written over. |
| `tape_media_content` | nothing | List the backups written to tape, as the server's catalog has them: each with the tape and media set it is on, newest first. |
| `tape_drive_control` | `--enable-write` | Work a tape drive: load a tape by label or slot, unload, eject, rewind or clean it, read the labels of the tapes in its changer (inventory), read what the tape in it holds into the server's catalog (catalog), or move a tape to the changer's export slot. |
| `tape_label` | `--enable-write` | Label a new tape so the server can use it: the tape in a drive with a label given, or with barcodes every new tape in its changer by its barcode, and put into a media pool. |
| `tape_format` | `--enable-delete` | Erase the tape in a drive, label and all, so it can be labelled again. |
| `tape_backup` | `--enable-write` | Write a datastore's backups to tape once, by hand: to a media pool's tapes, with a drive. |
| `tape_backup_job_run` | `--enable-write` | Run a tape backup job now, as it runs on its schedule: it writes the backups its datastore has, and its pool's media set does not, to tape. |
| `tape_restore` | `--enable-write` | Read backups back from a media set's tapes into a datastore: all of them, or some backups or namespaces alone. |
| `tape_media_update` | `--enable-write` | Mark a tape full, damaged or retired so it is no longer written to, or clear that; or say it has been taken to a vault, or brought back. |
| `tape_media_delete` | `--enable-delete` | Make the server forget a tape, such as one lost or destroyed: it and its catalog go from the server, and nothing on the tape itself changes. |
| `tape_key_list` | nothing | List the keys tapes are encrypted with: each one's fingerprint, its password's hint, and the media pools that use it. |
| `tape_key_create` | `--enable-write` | Make a key to encrypt tapes with, behind a password, or give the server one made elsewhere. |
| `tape_key_update` | `--enable-write` | Give a tape key a new password and hint. |
| `tape_key_restore` | `--enable-write` | Read a tape key back from the encrypted tape in a drive, which keeps a copy of its key behind its password: how tapes from a lost server are read on a new one. |
| `tape_key_delete` | `--enable-delete` | Remove a tape key from the server. |
| `tape_pool_list` | nothing | List every media pool, with its settings. |
| `tape_pool_get` | nothing | Read a media pool's settings, by the server's names for them, as tape_pool_update takes them. |
| `tape_pool_create` | `--enable-write` | Make a media pool. |
| `tape_pool_update` | `--enable-write` | Change a media pool's settings: only those given change, and unset puts others back to their defaults. |
| `tape_pool_delete` | `--enable-delete` | Remove a media pool. |
| `tape_backup_job_list` | nothing | List every tape backup job, with its settings. |
| `tape_backup_job_get` | nothing | Read a tape backup job's settings, by the server's names for them, as tape_backup_job_update takes them. |
| `tape_backup_job_create` | `--enable-write` | Make a tape backup job. |
| `tape_backup_job_update` | `--enable-write` | Change a tape backup job's settings: only those given change, and unset puts others back to their defaults. |
| `tape_backup_job_delete` | `--enable-delete` | Remove a tape backup job. |
