# CLAUDE.md

Guidance for Claude Code (claude.ai/code) when working in this repository.

## Purpose

waymark keeps DNS records pointed at a host's current address. It is a
one-shot command: a systemd timer starts it, it makes the records match the
address, and it exits. It is not a daemon.

It replaces a cron shell script that failed silently in two ways, and both are
requirements here:

- It kept updating a DNS provider the domain no longer used. waymark must
  detect when the configured provider is not authoritative for the zone (compare
  the zone's public NS records) and report it.
- It cached the new address even when the update failed, so it never retried.
  waymark compares against the live record and never treats a local cache as
  the truth.

## Status

The command updates A records through Cloudflare, started by a systemd timer. The
design below also covers a part that does not exist yet: Route 53.

- `main.go`: flags, exit codes and the `version` constant.
- `internal/config`: the config file's types, loading and validation.
- `internal/address`: the address sources.
- `internal/credential`: secrets from systemd credentials or the environment.
- `internal/provider`: the registry, and one file per provider.
- `internal/update`: the core logic, tested against an in-memory fake.
- `config.example.toml`: the documented example; tests load it.
- `systemd/`: the service and the timer.
- `README.md`: the install steps.

## Decisions

- **License:** GPLv3. Put `SPDX-License-Identifier: GPL-3.0-only` in source files.
- **Stack:** Go, built as a single static binary (`CGO_ENABLED=0`).
- **Module:** `github.com/joncbenderkh/waymark`
- **Initial version:** `0.1.0`
- **Repository:** public. Never commit tokens, zone IDs, real hostnames or
  addresses; use `host.example.com` and the documentation ranges
  (`192.0.2.0/24`, `2001:db8::/32`) in examples and tests.

## Design

### Providers

- Build on [libdns](https://github.com/libdns/libdns). Core code depends only on
  its `RecordGetter` and `RecordSetter` interfaces plus waymark's own
  `NameServers` method, never on a concrete provider.
- Cloudflare (`github.com/libdns/cloudflare`) ships first. Route 53
  (`github.com/libdns/route53`) is the expected second provider.
- A registry maps the provider name in the config to a constructor. Adding a
  provider means one new file and one registry entry, with no change to core code.
- `SetRecords` replaces every record with the same name and type. Touch only the
  configured names and types.
- Each provider also reports the name servers it assigned to a zone. Core code
  compares them with the zone's public NS records (`internal/update/authority.go`):
  - No match: the zone is served elsewhere. Do not write; fail.
  - Some match: update, and warn about the others.
  - The check itself fails: update anyway, but fail the run, so that a check that
    never works is noticed.
- Check how each provider treats settings such as TTL and Cloudflare's proxied
  flag before relying on them; an update must not silently change them.
- Cloudflare: the libdns package lists the whole zone and fails on any record it
  cannot parse, so `internal/provider/cloudflare.go` limits listings to A
  records. Extend that filter when adding AAAA.
- Cloudflare: updates leave out the proxied flag, so it stays as it is; a test
  guards this. Cloudflare writes an automatic TTL as 1 second, and proxied records
  always have it: any other configured TTL cannot be met there, and waymark
  reports a failure.

### Address sources

- `interface`: the address of a named network interface. This is the primary use
  case, including private LAN addresses, so private ranges are valid.
- `public`: the address seen by an external service, for hosts behind NAT.
  It asks `api.ipify.org` directly over IPv4, never through a proxy.
- Read interfaces through Go's `net` package; do not shell out to `ip`.
- Skip loopback and link-local addresses. Support A first and keep the types
  ready for AAAA.
- If no valid address is found, leave DNS unchanged and exit non-zero.

### Configuration and secrets

- A TOML config file (default `/etc/waymark/config.toml`) lists the records:
  name, zone, type, TTL, provider and source. Names are relative to the zone, as
  in libdns. A TTL is a duration string such as `"5m"`; a missing one means the
  record's current TTL is kept.
- Credentials never go in that file. Read them from systemd credentials
  (`ImportCredential=`, `$CREDENTIALS_DIRECTORY`), with environment variables as
  the fallback. Never log them.
- Document the least privilege needed: for Cloudflare, an API token limited to
  the one zone.

### Behavior

- Idempotent: when the live record already matches, make no write.
- Query the provider's API for the current value, not a caching resolver.
- `--dry-run` prints the intended change without writing.
- Any failure exits non-zero so systemd marks the unit failed. One record's
  failure must not stop the others.
- Log with `log/slog` to stderr; the journal stores it. No log files.

### systemd

- Ship `waymark.service` (`Type=oneshot`, sandboxed, `DynamicUser=yes`) and
  `waymark.timer` (`OnBootSec=`, `OnUnitActiveSec=`, `RandomizedDelaySec=`).
- Order the service after `network-online.target`.
- The service takes the token with `ImportCredential=` (systemd 254), which finds
  it encrypted or plain in the credential stores. No setting in the unit depends
  on the form used.
- The sandbox must keep `AF_NETLINK`: Go reads interface addresses over it.
- The units live in `systemd/`. CI checks them with `systemd-analyze verify`, and
  the release attaches them.

## Testing

- Test core logic against an in-memory fake of the libdns interfaces. Tests must
  not need network access or real credentials.
- Cover at least: unchanged address, changed address, missing record, failed
  update followed by a retry, no valid address, and a provider that is not
  authoritative for the zone.

## Commands

```sh
CGO_ENABLED=0 go build -trimpath -o waymark .   # build
go test ./...                                   # test
golangci-lint run                               # lint (v2.16 or later)
# units; the binary must be installed at the path in ExecStart=
systemd-analyze verify --recursive-errors=no systemd/waymark.service systemd/waymark.timer
```

CI runs the same four. Both workflows pin the Go minor version: bump them
together, along with golangci-lint in `ci.yml`.

To release, set `version` in `main.go`, merge, then push the matching tag
(`v0.1.0`); the release workflow refuses a tag that differs or a commit that is
not on `main`.

## Workflow

- `main` is protected. Every change goes on a branch in its own worktree beside
  `main/`, and lands through a pull request.
- Commits use `<type>(<scope>): <subject>`, imperative, 50 characters or fewer.
- Issues live in cairn, project `WAYMARK`, reached through the `cairn` MCP server.
  Do not open GitHub issues or use GitHub closing keywords. Name the issue in the
  branch (`waymark-3-short-name`) and link it in the PR body. The workspace id,
  link format and workflow are in `~/projects/CLAUDE.md`.
