# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/). The release workflow refuses a tag
whose `## [x.y.z]` section is missing.

## [Unreleased]

## [0.2.0] - 2026-12-16

### Added

- Read-only Model Context Protocol (MCP) server mounted at `/mcp` on the hub over HTTPS, authenticated with bearer API tokens (`dbn_` prefix, SHA-256 hashed in SQLite via migration `0007_api_tokens.sql`). Exposes 9 read-only tools: `get_overview`, `get_host`, `list_errors`, `get_error`, `query_logs`, `get_log_context`, `get_performance`, `get_database`, and `list_alerts`.
- `didban token` CLI subcommand (`create`, `list`, `revoke`) to manage hub API tokens.
- MIT license (`LICENSE`).

### Changed

- **Breaking:** Agent checks (`checks.http`, `checks.exec`, `checks.backups`), RabbitMQ check metadata (`checks.rabbitmq`), and named `actions` are now config-driven in `agent.json` instead of compiled-in app catalogs. Existing `agent.json` files using boolean flags for these fields must be updated to the structured list format documented in `docs/reference/agent-config.md`.
- **Breaking:** Removed deployment-specific defaults and hardcoded names across the hub, agent, installer, deploy examples, and docs. `hub.json` no longer sets a default project in `group_access_500`, and `didban install` defaults to generic host/app names (`web`, `didban`).
- Redesigned the static landing page in `site/` for mobile with an interactive monitoring preview and Didban eye favicons.

### Fixed

- The firewall command printed by `didban install agent` now names the address the hub host really uses to reach the agent (from `ip route get`), not the hub's UI address, which differ on hosts with two networks.
- `didban install hub` asks for the admin password again when it is rejected (too short, or the two entries differ), and a password still unset after three tries is a warning with the command to run later instead of a failed install.

## [0.1.2] - 2026-12-03

### Fixed

- `install.sh` no longer fails when there is no controlling terminal (non-interactive ssh, CI).

## [0.1.1] - 2026-12-03

### Added

- One-command install: `install.sh` downloads and verifies a release, and `didban install hub` / `didban install agent` set up the service user, certificates, agent, hub, Loki and the remote-agent bundles. The manual steps remain in `docs/operations/install.md`.
- Performance page (`/performance`, `GET /api/performance`): p50, p90, p95 and
  p99 response times and availability for every agent check, with a percentile
  chart per check, and p50, p95 and p99 of CPU, memory and load for every host,
  over 1 h, 24 h, 7 d or 30 d. Every check run is now stored for 30 days
  (migration `0006_check_samples.sql`, about one row a minute per check), so
  percentiles are exact. Host percentiles over 7 d and 30 d are taken over the
  5-minute averages and the page says so.
- Static landing page in `site/`, published to GitHub Pages by
  `.github/workflows/pages.yml`.
- Documentation site built with MkDocs (Material theme): getting started, a
  user guide for every UI page, operations, reference (config, CLI, HTTP API,
  security, build tags) and project pages. It is published at `/docs/` next to
  the landing page by the Pages workflow, and CI runs `mkdocs build --strict`.

### Changed
- `docs/operations/install.md` is split into install, add-db, Telegram
  alerts, checks and named actions pages, plus new upgrade and
  troubleshooting pages.

## [0.1.0] - 2026-12-03

First release. Nothing has run on the production hosts yet: deploy with
`docs/operations/install.md` and check the items under "Known gaps" in
`docs/development.md` against the real hosts.

### Added
- M1: agent, hub, Docker log collection, error groups, and the Overview, App,
  Service, Logs, Errors and Host screens; UI built on SakaniUI.
- M2 web checks: HTTP and certificate, RabbitMQ queues, runner units and
  the Django exec checks, shown on Overview, App, Service and Host screens.
- M3 `db` agent: systemd unit states, PostgreSQL statistics over the local
  socket, journald logs of service units (read with `journalctl` and a fixed
  argument list; the `nojournal` build tag removes it), and the PostgreSQL and
  backup checks. Database page, a Units panel on the host page, and unit logs
  in Logs.
- `didban keys add-agent` issues a certificate for another agent from the
  existing CA, so a host can be added without replacing any certificate.
- M4 Telegram alerts: the twelve rules of the design spec with editable
  thresholds, one message on firing and one on recovery, reminders every 2 h,
  grouping, mutes (per rule, per alert, until resolved), history, and a daily
  summary. Alerts and Settings pages (Telegram target, thresholds, change
  password); the bot token and proxy credentials are write-only. New hub config
  fields `public_url`, `timezone` and `heartbeat_at`.
- M5 named actions: a fixed list compiled into the web agent (restart a
  service, rebuild the search index, sync Analytics), off unless the agent
  config says `actions: true`. An Actions page with a confirmation that names
  what will run, live output, run history, an audit row per run, and a Telegram
  notice when a run ends. The `noexec` build removes it.
- README, CI workflow, tagged-release workflow (binaries, SHA256SUMS, GHCR
  image), Dependabot configuration, PR and issue templates.
