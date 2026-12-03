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
  sets the single admin password.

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

Production install on the host is in
[docs/operations/install.md](docs/operations/install.md). Each tagged release
publishes `didban_<version>_linux_{amd64,arm64}.tar.gz` with `SHA256SUMS`, and
the image `ghcr.io/erfuun/didban:<version>`.

## Development

Requires Go (see `go.mod`) and [Bun](https://bun.sh).

```sh
go test ./...
cd web && bun install --frozen-lockfile && bun test && bun run typecheck && bun run lint && bun run build
```

See [CONTRIBUTING.md](CONTRIBUTING.md) and [CHANGELOG.md](CHANGELOG.md).

## Status

M1 (agent, hub, logs, errors), M2 (risweb checks), M3 (the `risdb` agent,
PostgreSQL, backups and journald logs), M4 (Telegram alerts) and M5 (named
actions) are done; known gaps are listed in
[docs/development.md](docs/development.md).
