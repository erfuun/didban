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
