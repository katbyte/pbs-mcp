# pbs-mcp - a Proxmox Backup Server MCP server, CLI and Go SDK

[![GitHub release](https://img.shields.io/github/v/release/katbyte/pbs-mcp?color=blueviolet)](https://github.com/katbyte/pbs-mcp/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/katbyte/pbs-mcp?color=00ADD8)](https://github.com/katbyte/pbs-mcp/blob/main/go.mod)
![build](https://github.com/katbyte/pbs-mcp/actions/workflows/build.yaml/badge.svg)
![tests](https://github.com/katbyte/pbs-mcp/actions/workflows/pr-tests.yaml/badge.svg)
![acceptance](https://github.com/katbyte/pbs-mcp/actions/workflows/pr-acceptance.yaml/badge.svg)
![lint](https://github.com/katbyte/pbs-mcp/actions/workflows/pr-golangci-lint.yaml/badge.svg)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/katbyte/pbs-mcp/badges/coverage.json)](https://github.com/katbyte/pbs-mcp/actions/workflows/coverage.yaml)

An [MCP](https://modelcontextprotocol.io) server, CLI and Go SDK for looking after a [Proxmox Backup Server](https://www.proxmox.com/en/proxmox-backup-server) from Claude Code, Claude Desktop, or any other MCP client.

**It was made mainly to get a Go SDK for [pbs-exporter](https://github.com/katbyte/pbs-exporter).** A server with a tool for much of the backup server tests an SDK far harder than an exporter that reads a handful of things. So the SDK lives here, and the exporter imports it.

**Detection is code, correction is judgment.** The audits only report what is wrong. Nothing on the server is changed unless a separate tool is asked to change it.

## Install

Take a binary from [the releases](https://github.com/katbyte/pbs-mcp/releases), run the image `ghcr.io/katbyte/pbs-mcp`, or build it with `make install`. It is built and tested against Proxmox Backup Server 4.2.

Every release is signed with cosign and carries a record of how it was built. To check a download, or the image:

```bash
gh attestation verify pbs-mcp_*_linux_amd64.tar.gz --repo katbyte/pbs-mcp
gh attestation verify oci://ghcr.io/katbyte/pbs-mcp:latest --repo katbyte/pbs-mcp
```

## Quick start

Make an API token in the server's interface (Configuration, then Access Control, then API Token), and give it and its user the `Audit` role on `/`. [Connecting](docs/connecting.md) has the roles for changing things too.

```bash
export PBS_SERVER=pbs.example.net
export PBS_TOKEN='mcp@pbs!reader:...'   # as the server shows it when made
export PBS_FINGERPRINT=...              # from the server's dashboard: Show Fingerprint
pbs-mcp info
```

Register it with Claude Code. It only reads unless `--enable-write` is given, and `--ask` beside it asks you before each change.

```bash
claude mcp add pbs -e PBS_SERVER=pbs.example.net -e PBS_TOKEN='mcp@pbs!reader:...' -e PBS_FINGERPRINT=... -- pbs-mcp serve
```

## What is here

| | |
|---|---|
| `sdk/pbs` | a typed client with a method for every API call, generated from the server's own description |
| `sdk/pbstest` | a stand-in server for tests |
| `tools` | the MCP tools, and which of them a session gets |
| `pbs-mcp serve` | the MCP server, over stdio or HTTP |
| `pbs-mcp tools` | lists the tools the flags would load, with no server |
| `pbs-mcp info` | checks an address, a certificate and a token |

## Toolsets

A session loads `core` and `audit` unless `--toolsets` names others, or `all`. It only reads until `--enable-write` is given, and removes nothing until `--enable-delete` is given as well. [Tools](docs/tools.md) lists every tool and what each set costs a client.

| toolset | what it covers |
|---|---|
| `core` | which server this is, its datastores, and its tasks with their logs |
| `audit` | what is wrong, from every audit below |
| `backups` | namespaces, backup groups and backups: their notes, files and owners; protected, pruned, verified, moved and removed |
| `datastores` | datastores and S3 endpoints, made, changed and removed |
| `jobs` | garbage collection, verify, prune and sync jobs, the servers copied to and from, speed limits, and the keys copies are encrypted with; each run when asked, a copy made by hand, and a task stopped |
| `access` | users, realms, tokens and who may do what, with a backup client's token made in one step |
| `notifications` | where word of a job goes and which word goes where, with a test sent |
| `system` | the server's settings, logs, load, network, disks, services, packages, certificate, subscription, metrics servers and ACME plugins |
| `tape` | tape drives, tapes and what is on them, media pools and tape jobs, writing to tape and reading back, and tape keys |

## Audits

Each audit only reports, and changes nothing. [Audits](docs/audits.md) has every rule.

| audit | what it catches |
|---|---|
| `audit_all` | every audit below at once, counted by audit and severity: where to start |
| `audit_space` | a datastore nearly full or filling fast, one that cannot be read, one in maintenance, a removable one not plugged in |
| `audit_jobs` | a job that failed, is off or has no schedule, damaged data still in use, a datastore nothing verifies or prunes |
| `audit_backups` | a newest backup that failed its verify, a guest not backed up lately |
| `audit_tasks` | a backup that failed with no later one that worked, a task the server lost track of, one running too long |

## Settings

| flag | environment | what it is |
|---|---|---|
| `--server` | `PBS_SERVER` | the server's address; https and port 8007 unless given |
| `--token` | `PBS_TOKEN` | the API token, `user@realm!name:secret` |
| `--token-file` | `PBS_TOKEN_FILE` | a file holding the token, in place of `--token` |
| `--fingerprint` | `PBS_FINGERPRINT` | the server's certificate fingerprint, from its dashboard |
| `--ca-file` | `PBS_CA_FILE` | the authority that signed the server's certificate |
| `--skip-certificate-check` | `PBS_SKIP_CERTIFICATE_CHECK` | take whatever certificate the server shows |
| `--enable-write` | `PBS_ENABLE_WRITE` | load the tools that change something |
| `--enable-delete` | `PBS_ENABLE_DELETE` | load the tools that delete too; needs `--enable-write` |
| `--ask` | `PBS_ASK` | ask you before each call of a tool the two above load; needs `--enable-write` |
| `--toolsets` | `PBS_TOOLSETS` | which groups of tools to load; `core` and `audit` by default, `all` for every one |
| `--allow-tools`, `--deny-tools` | `PBS_ALLOW_TOOLS`, `PBS_DENY_TOOLS` | add or take away tools by name |
| `--listen` | `PBS_LISTEN` | serve over HTTP on this address, in place of stdio |
| `--auth-token` | `PBS_AUTH_TOKEN` | the token an HTTP client must send |
| `--allow-no-auth` | `PBS_ALLOW_NO_AUTH` | serve over HTTP with no token, for anyone who can reach the port |
| `--config` | `PBS_CONFIG` | read settings from this file, in place of `~/.pbs-mcp` |
| `--log` | `PBS_LOG` | how much to log: `info`, `debug` or `trace` |

The same settings can go in a `.pbs-mcp` file in your home directory, as `SERVER=...` or `TOKEN_FILE=...` lines. A name in it that is no setting stops the start. No file in the current directory is read.

## Use it from Go

```go
trust, err := httpc.Certificate{Fingerprint: fingerprint}.TLS()
if err != nil {
	return err
}
c, err := pbs.Connect("pbs.example.net", token, client.WithTLS(trust))
if err != nil {
	return err
}

stores, err := c.GetAdminDatastore(ctx)
```

[Using the SDK from Go](docs/sdk.md) covers tasks, logs, errors and the stand-in server.

## How this is built

- I set the design, the scope and the rules, and decide what stays.
- The SDK and the tools are each tested against a real Proxmox Backup Server in Docker, started clean for every run and filled with made-up backups, some damaged on purpose. Every tool must answer in that run or it fails.
- Every read the API has is called and checked against the API's own description.
- Everything pbs-exporter asks a server is asked the same way, with a token that may only look.
- CI runs on every push to main: build, unit tests with the race detector, the live tests, golangci-lint, CodeQL, govulncheck, a Trivy scan of the binary, zizmor, actionlint, yamllint, shellcheck, typos, markdownlint, and a check of the vendored dependencies.

## More

- [Tools](docs/tools.md): every tool by toolset, and what each set costs a client
- [Audits](docs/audits.md): every rule each audit holds a server to
- [Connecting](docs/connecting.md): certificates, and the roles a token needs
- [Using the SDK from Go](docs/sdk.md)
- [Development](docs/development.md): the checks, and the live tests against a real server
- [What the server says about its API, and what it leaves out](api-defs/README.md)
- [Contributing](CONTRIBUTING.md) and [the changelog](CHANGELOG.md)
