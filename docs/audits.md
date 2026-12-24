# Audits

Each audit only reports. Nothing on the server is changed by one. Every finding has a severity, a one-word check that `by_check` counts, what it is about, and a sentence saying what it means.

- **critical**: backups are at risk or already lost.
- **warning**: they will be, if left.
- **notice**: worth knowing, and harming nothing yet.

`checked` says how many things an audit looked at. No findings beside nothing checked means there was nothing to look at, not that all is well. A token sees only the datastores it has a role on, so an audit sees no more than that either.

## audit_all

Runs every audit below at its usual limits and answers one list, the gravest first. Each finding names the audit that found it, and each audit is counted by severity. Start here, then run an audit with a count above none for its own limits.

## audit_space

Looks at every datastore, and at the disk the server runs from.

| check | severity | found when |
|---|---|---|
| `datastore_unreadable` | critical | the server cannot read the datastore's space, so backups to it are likely to fail |
| `datastore_full` | critical | the datastore is 95% full or more |
| `datastore_full` | warning | it is `full_percent` full or more, 80 unless given |
| `datastore_filling` | warning | at the rate it fills, it is full within `full_days`, 30 unless given |
| `datastore_in_maintenance` | warning | it is read-only or offline for maintenance, so backups to it fail |
| `datastore_not_mounted` | notice | it is on a removable disk that is not plugged in |
| `server_disk_full` | critical, warning | the server's own disk is 95% or `full_percent` full. Needs `Sys.Audit`, and is skipped without it |

## audit_jobs

Looks at the garbage collection of every datastore and at every verify, prune and sync job, by how its last run ended.

| check | severity | found when |
|---|---|---|
| `verify_failed` | critical | the last verify found a damaged backup |
| `damaged_data_in_use` | critical | the last garbage collection found data a verify marked damaged that backups still use |
| `gc_failed`, `prune_failed`, `sync_failed` | warning | the last run failed. A run that ended with warnings is a notice, and one the server lost track of a warning |
| `gc_unscheduled` | warning | the datastore has no garbage collection scheduled, so pruned backups never free their space |
| `datastore_unverified` | warning | no scheduled verify job covers the whole datastore, every namespace in it |
| `prune_off` | notice | a prune job is switched off |
| `prune_keeps_all` | notice | a prune job has no rules, so it keeps everything |
| `verify_unscheduled`, `prune_unscheduled`, `sync_unscheduled` | notice | a job has no schedule, so it runs only when asked |
| `datastore_unpruned` | notice | no prune job runs on the datastore. Proxmox VE's backup jobs can prune for it, which the server cannot see |

A datastore offline or not plugged in is not asked for verify or prune jobs.

## audit_backups

Looks at every backup group in every namespace of every datastore it can read.

| check | severity | found when |
|---|---|---|
| `newest_backup_damaged` | critical | the group's newest backup failed its last verify, so it cannot be restored whole |
| `backup_damaged` | warning | an older backup failed its last verify |
| `backup_stale` | warning | the group's newest backup is older than `stale_days`, 7 unless given: its backups stopped, or the guest is gone and its backups are left over |

## audit_tasks

Looks at the tasks of the last `days`, 7 unless given, that are not a job's: backups, restores and the like. Only the newest try of each counts, so a backup that failed and then worked is not a finding.

| check | severity | found when |
|---|---|---|
| `backup_failed` | critical | the newest backup of a guest failed |
| `<type>_failed` | warning | the newest task of another kind failed, or the server lost track of any task. One that ended with warnings is a notice |
| `task_long_running` | notice | a task has run for more than a day |

Jobs are left to `audit_jobs`, which reads how each last ran.
