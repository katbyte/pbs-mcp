# Connecting to a Proxmox Backup Server

How the address, the certificate and the API token are used. The settings themselves are listed in the [README](../README.md#settings).

## The address

`pbs.example.net` is enough: the address is https on port 8007 unless it says otherwise.

## The certificate

A Proxmox Backup Server comes with a certificate it signed itself. Nothing trusts it unasked, and it is not checked by name.

**Give its fingerprint.** The dashboard shows it (Show Fingerprint), as does `proxmox-backup-manager cert info` on the server. Pass it with `--fingerprint` (`PBS_FINGERPRINT`). Only a server showing that certificate is spoken to, whatever name and dates are on it. This is how Proxmox VE trusts a backup server too.

**Or give the server a proper certificate.** One made out to its own name needs nothing, or `--ca-file` (`PBS_CA_FILE`) for an authority of your own.

**Or switch the check off.** `--skip-certificate-check` (`PBS_SKIP_CERTIFICATE_CHECK=true`) takes whatever certificate is shown, which means nothing proves it is your server that answers, and the token is sent all the same.

A certificate that is refused says which of these to use.

## The token

Make it in the interface (Configuration, then Access Control, then API Token) or with `proxmox-backup-manager user generate-token`. Give it as the server shows it when made: `user@realm!name:secret`. `--token-file` (`PBS_TOKEN_FILE`) reads it from a file instead.

A token may do no more than its user, so each role below goes to both.

**To look**, which is all the default tools do:

| role | path | what it shows |
|---|---|---|
| `Audit` | `/` | the datastores, their backups and jobs, and the server itself |
| `RemoteAudit` | `/remote` | the other servers backups are copied from, and the jobs that copy from them |

**To change things**, with `--enable-write`. `Admin` on `/` lets every tool work; each row below is enough for its part:

| role | path | what it allows |
|---|---|---|
| `DatastoreAdmin` | `/datastore` | run garbage collection, verify and prune jobs; protect, prune, move and remove any backup |
| `Admin` | `/datastore` | make and remove datastores, which `DatastoreAdmin` may not |
| `RemoteSyncOperator` | `/remote` | copy from another server; `RemoteSyncPushOperator` copies to one |
| `Admin` | `/access` | users, realms, tokens and who may do what |
| `Admin` | `/system` | the server's settings, services, packages, certificate and notifications |
| `TapeAdmin` | `/tape` | tape drives, tapes, media pools and tape jobs |
| `Admin` | `/system/tasks` | stop a task someone else started; a token can stop its own without it |

**Some things no token may do.** Changing the network or the WebAuthn settings and finding tape drives are for root on the server. Adding or removing a second factor, or setting a password, needs that user's own password, so they are done in the web interface.

A narrower role works where it covers the call: `DatastorePowerUser` protects and removes only backups the token owns. `server_info` lists what the token may do, and says when it cannot do what its tools ask.

## Logging

`--log` (`PBS_LOG`) sets how much is logged: `info`, `debug`, or `trace` for every call, with the token hidden.
