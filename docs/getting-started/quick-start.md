# Quick start (dev stack)

This runs the hub, an agent, Loki and a `logdemo` service on your own machine.
`logdemo` replays the log fixtures in `testdata/logs/` every 20 seconds with
fresh timestamps, so errors and tracebacks keep arriving.

## You need

- [Go](https://go.dev/dl/) (the version in `go.mod`)
- Docker with Compose
- [Bun](https://bun.sh), only if you want to work on the UI

## Steps

1. **Create the dev keys once.** `deploy/dev/keys/` is gitignored. Never
   commit it.

    ```sh
    go run ./cmd/didban keys init -out deploy/dev/keys -hub-ip 127.0.0.1 -agent agent
    ```

2. **Start the stack.**

    ```sh
    docker compose -f deploy/dev/compose.yml up -d --build
    ```

3. **Set a dev password** (at least 12 characters). It is read from standard
   input, so it can be piped.

    === "Interactive"

        ```sh
        docker compose -f deploy/dev/compose.yml exec -it hub /didban user set-password -data /data
        ```

    === "From a file"

        ```sh
        docker compose -f deploy/dev/compose.yml exec -T hub /didban user set-password -data /data < deploy/dev/keys/dev-password
        ```

4. **Open <https://127.0.0.1:8443/>** and accept the dev certificate. Sign in
   as `admin` with the password you set.

## What to look at

- **Overview**: the host is `agent`.
- **Logs**: pick the service `logdemo`.
- **Errors**: the traceback fixture groups as
  `KeyError: 'org_unit' (apps.cartable.selectors:scope_for)`, because the
  title uses the innermost application frame.

!!! tip "Port already taken?"
    If Windows reserves port 8443 (the container fails to start with
    "forbidden by its access permissions"), set `DIDBAN_DEV_PORT=18443` in
    `deploy/dev/.env` (gitignored) and use that port.

!!! warning "Dev only"
    The dev agent runs as root and mounts the Docker socket and `/proc`
    read-only (`proc_root` is `/host/proc`). That is for Docker Desktop only.
    Production runs the agent as the `didban` user; see
    [Install on risweb](../operations/install.md).

## Working on the UI

`bun run dev` in `web/` rebuilds `web/dist` on every change, and
`didban hub -config ... -web-dir web/dist` serves it from disk instead of the
embedded copy. The full test commands are in [Development](../development.md).
