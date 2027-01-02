# Changelog

## Unreleased

### Added

- **Signed releases**, each with a record of how it was built. `gh attestation verify` checks a download.

### Changed

- **A release needs a signed tag.** One made without `git tag -s` stops before anything is built.

## 0.3.0 (2026-12-26)

### Breaking

- **One settings file, in your home folder.** One in the current folder is no longer read; `--config` names another.
- **A name in the settings file that is no setting stops the start.** Before, it did nothing.
- **`--read-only` is gone.** Drop it, as every tool only reads unless `--enable-write` is given.

### Added

- **`--log` sets how much is logged.** `LOG=debug` in the settings file does too.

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
