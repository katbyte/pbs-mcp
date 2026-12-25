# Changelog

## 0.2.0 (2026-12-25)

### Breaking

- **The SDK's whole numbers are `int64`.** Code holding one in an `int` needs changing.

### Fixed

- **The 386 and arm builds read big numbers.** A datastore, disk or memory over 2 GB no longer fails.
- **A backup with no size no longer says it holds nothing.** `backup_snapshot_list` leaves the size out when the server gives none.

## 0.1.0 (2026-12-24)

### Added

- **An MCP server for Proxmox Backup Server.** 163 tools that set it up, use it and look after it, from backups to tape, with four audits.
- **A Go SDK for the whole API.** A typed method for every call, and a stand-in server for tests.
- **Every change says what it would do first.** Each write takes `dry_run`; removing anything needs `confirm`.
- **Changes can wait for your yes.** With `--ask` beside `--enable-write`, each change or delete asks you first.
- **Secrets stay out of the chat and the log.** Tokens, keys and passwords go through files, and a mistyped settings line is not logged.
