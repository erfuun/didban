# Didban (دیده‌بان)

A small, friendly monitoring app for a handful of servers. One web UI answers
"is everything up?", "what broke?", "what is this app doing?" and "how loaded
are the servers?" without a query language, and runs next to an existing
Grafana/Prometheus stack instead of replacing it.

- **Overview**: every app, service and host, green or red, plus background checks
  (HTTP and certificate, RabbitMQ queues, runner units, Django exec checks).
- **Errors**: log errors and tracebacks grouped by cause.
- **Logs**: searchable Docker container logs, live or past (stored in Loki).
- **Hosts**: CPU, load, memory and disk per host and per container.
- **Performance**: p50, p95 and p99 response times and availability of every
  check, and how busy each host was, over 1 hour to 30 days.
- **Databases**: PostgreSQL statistics, systemd unit states and backup checks
  from database-host agents, with journald logs of service units.
- **Alerts**: twelve rules with editable thresholds, sent to Telegram once on
  firing and once on recovery, with mutes, history and a daily summary.
- **Actions**: named actions configured in `agent.json` (restart a service, run
  a maintenance command) run from the UI with a confirmation. Off unless the
  agent config defines them.
- **MCP**: stateless, read-only Streamable HTTP server at `/mcp` over HTTPS,
  authenticated with bearer API tokens (`didban token create`), exposing 9
  read-only tools for coding agents to inspect fleet health, errors, logs,
  performance, PostgreSQL/backups, and alerts.

## Documentation

Full documentation (user guide, operations, reference) is published at
<https://erfuun.github.io/didban/docs/> and lives in [`docs/`](docs/). Build it
locally with `pip install -r requirements-docs.txt && mkdocs serve`.

## Architecture

One Go binary with two modes, plus Loki:

- **agent**: runs on each host (systemd service). Reads Docker and `/proc`,
  runs checks, and serves the hub over mutual TLS.
- **hub**: a container that polls agents, stores metrics and errors in SQLite,
  pushes logs to Loki, and serves the embedded React UI over TLS.
- `didban keys init` creates the CA and certificates; `didban user set-password`
  sets the single admin password; `didban token` manages bearer API tokens for
  `/mcp`.

The full design is in
[docs/superpowers/specs/2026-11-27-didban-design.md](docs/superpowers/specs/2026-11-27-didban-design.md).

## Quick start (dev)

```sh
go run ./cmd/didban keys init -out deploy/dev/keys -hub-ip 127.0.0.1 -agent agent
docker compose -f deploy/dev/compose.yml up -d --build
```

Then open <https://127.0.0.1:8443/>. Full steps (password, log demo data) are
in [docs/development.md](docs/development.md).

## Install

Production install is one command (see
[docs/operations/install.md](docs/operations/install.md)):

```sh
curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh \
  | sudo sh -s -- hub --hub-ip 192.0.2.10 --db db=198.51.100.20
```

 The latest release is
[v0.1.0](https://github.com/erfuun/didban/releases/tag/v0.1.0). Each tagged
release publishes `didban_<version>_linux_{amd64,arm64}.tar.gz` with
`SHA256SUMS`, and the image `ghcr.io/erfuun/didban:<version>`.

## Development

Requires Go (see `go.mod`) and [Bun](https://bun.sh).

```sh
go test ./...
cd web && bun install --frozen-lockfile && bun test && bun run typecheck && bun run lint && bun run build
```

See [CONTRIBUTING.md](CONTRIBUTING.md) and [CHANGELOG.md](CHANGELOG.md).

## Landing page

The static landing page lives in [`site/`](site/) (plain HTML and CSS, no build
step). `.github/workflows/pages.yml` publishes it to GitHub Pages when `site/`
changes on `main`; the one-time setup is Settings, Pages, Source: GitHub
Actions. Preview it locally with `python3 -m http.server -d site`.

## Status

M1 (agent, hub, logs, errors), M2 (background checks), M3 (database-host agent,
PostgreSQL, backups and journald logs), M4 (Telegram alerts) and M5 (named
actions) are done; known gaps are listed in
[docs/development.md](docs/development.md).
