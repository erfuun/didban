# Development

## Tests

```sh
go test ./...                  # Go suite (also runs on Windows)
go vet ./... && gofmt -l .     # gofmt must print nothing
cd web && bun test && bun run typecheck && bun run lint && bun run build
```

The race detector needs cgo, and the Windows dev host has no cgo toolchain,
so run it in the golang container (from Git Bash):

```sh
MSYS_NO_PATHCONV=1 docker run --rm -v "$(pwd -W)":/src -w /src golang:1.27 go test -race ./...
```

`internal/deploycheck` guards the deploy files: every `ports:` entry in
`deploy/compose.yml` must bind `192.168.51.33`, every one in
`deploy/dev/compose.yml` must bind `127.0.0.1`, and Loki publishes nothing.

## Dev stack

The stack in `deploy/dev/compose.yml` runs the hub, an agent, Loki and a
`logdemo` service that replays `testdata/logs/*.log` every 20 seconds with fresh
timestamps, so errors and tracebacks keep arriving. The hub listens on
`https://127.0.0.1:8443/` only. If Windows reserves that port (the container
fails to start with "forbidden by its access permissions"), set
`DIDBAN_DEV_PORT=18443` in `deploy/dev/.env` (gitignored) and use that port.

1. Create the dev keys once. `deploy/dev/keys/` is gitignored; never commit it.

   ```sh
   go run ./cmd/didban keys init -out deploy/dev/keys -hub-ip 127.0.0.1 -agent agent
   ```

2. Start the stack.

   ```sh
   docker compose -f deploy/dev/compose.yml up -d --build
   ```

3. Set a dev password through `exec`. It is read from standard input, so it can
   be piped. Keep it outside git (for example in `deploy/dev/keys/dev-password`,
   which is gitignored along with the rest of that directory).

   ```sh
   docker compose -f deploy/dev/compose.yml exec -it hub /didban user set-password -data /data
   # non-interactive: pipe one line (at least 12 characters), with -T instead of -it
   docker compose -f deploy/dev/compose.yml exec -T hub /didban user set-password -data /data < deploy/dev/keys/dev-password
   ```

4. Open `https://127.0.0.1:8443/` and accept the dev certificate. In the
   Overview the host is `agent`; in Logs pick the service `logdemo`. The traceback
fixture groups as `KeyError: 'org_unit' (apps.cartable.selectors:scope_for)`,
because the title uses the innermost application frame.

The dev agent runs as root and mounts the Docker socket and `/proc` read-only
(`proc_root` is `/host/proc`). That is for Docker Desktop only; production runs
the agent as the `didban` user (see `docs/operations/install.md`).

For UI work, `bun run dev` rebuilds `web/dist` on change, and
`didban hub -config ... -web-dir web/dist` serves it from disk.

## M1 scope and known gaps

M1 delivers the agent, the hub, Docker log collection, error groups and the
Overview, App, Service, Logs, Errors and Host screens. M2 adds the risweb
checks of spec §7.4 (HTTP and certificate, RabbitMQ queues, runner units, the
two Django exec checks), shown on the Overview, App, Service and Host
screens. M3 adds the `risdb` agent (units, PostgreSQL, journald logs), the
PostgreSQL and backup checks and the Database page. M4 adds Telegram alerts
(the rules of spec §10, mutes, history, the daily summary) and the Settings
page. M5 adds the named actions (restart, search reindex, ScholarAtlas sync)
with the Actions page, an audit row per run and a Telegram notice. These parts of the design spec
(`docs/superpowers/specs/2026-11-27-didban-design.md`) are not in M1, or
behave differently from what the spec suggests:

- **systemd units as a log source (§9.4).** Logs can only be picked by Docker
  service. Units arrive in M3, together with journald collection.
- **Error group detail (§9.5).** The detail shows the latest sample's full
  text. Other samples and the request path are not shown yet.
- **Restarts timeline (§9.3).** The Service page shows the restart count but
  no timeline.
- **Disk IO and network charts (§7.2).** Host charts cover CPU, load, memory
  and disk usage, and container charts cover CPU and memory. Disk IO is not
  collected. The agent reports network rx/tx byte counters, but the hub
  neither stores nor charts them.
- **Loki response cap.** The hub caps how much of a Loki response it reads.
  A very wide range with many long events (tracebacks) can exceed the cap,
  and the Logs page then says logs are not available. Retrying does not help:
  narrow the time range or add a filter.
- **Session idle timeout.** The UI polls the hub, and each poll refreshes the
  session. An open tab therefore stays signed in until it is closed, and the
  12-hour idle timeout only ends sessions whose tab is gone. This is accepted
  for a single-operator tool.
- **Lines over 16 KiB.** Docker's json-file driver splits a message over
  16 KiB into partial entries, and the agent does not rejoin them. A longer
  line may therefore arrive split into several log lines, or as one line
  with Docker's timestamps inside the text. The agent also cuts
  any line at 64 KiB and appends ` … [truncated]`.
- **Log fixtures.** The parsers and error grouping are tested against
  fixtures in `testdata/logs/` that were derived from the documented log
  formats, not captured from production. After the first deploy, check them
  against real Afraz, Gunicorn, Celery and nginx logs, and update the fixtures
  where they differ.
- **Actions (§7.5).** Force-recreating a service is not an action: it needs
  the Compose files, which Didban never reads. Only the ISI variant of the
  ScholarAtlas sync is in the list; add the others in
  `internal/agent/actions/catalog.go`. The output of a run is cut at 64 KB, and
  a command that outlives its 30 minute limit is abandoned, not killed (Docker
  cannot signal an exec). The agent forgets finished runs after its own restart,
  so a run that was going then ends as Lost.
- **Check intervals (§9.9).** Settings edits the alert thresholds, the
  Telegram target and the password, but not how often each check runs. The
  intervals are compiled into the agent, because the agent schedules its own
  checks and the hub cannot change what it runs.
- **Alert windows after a restart.** The windows behind the restart-loop and
  error-burst rules, and notices of new errors that were not yet sent, are
  kept in memory. Firing alerts and recoveries are stored and survive.
