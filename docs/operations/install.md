# Install on risweb

## Quick install (one command)

On risweb, as an administrator, with Docker and the Compose plugin installed.
This installs the agent and the hub, creates the certificates, starts Loki, and
asks for the admin password. Add `--db NAME=IP` for each PostgreSQL host and
`--agent NAME=IP` for any other host:

```sh
curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh \
  | sudo sh -s -- hub --hub-ip 192.168.51.33 --db risdb=10.0.200.42 --timezone Asia/Tehran
```

The script downloads the latest release (`DIDBAN_VERSION=0.1.0` pins one),
checks it against `SHA256SUMS`, installs `/usr/local/bin/didban`, and runs
`didban install hub`. The hub image is `ghcr.io/erfuun/didban:<version>`; to use
one you built yourself, add `--image didban:local`. Re-running it is safe: the
CA, `agent.json` and `hub.json` are never overwritten.

For each `--db`/`--agent` host it writes `/etc/didban/bundles/agent-NAME.tar.gz`
(it contains that host's private key; delete it after copying). On that host:

```sh
scp /etc/didban/bundles/agent-risdb.tar.gz root@10.0.200.42:/root/
ssh root@10.0.200.42 'curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh | sh -s -- agent --bundle /root/agent-risdb.tar.gz'
```

That installs the binary and the agent service, and for a `--db` host also
creates the read-only PostgreSQL role `didban` (`pg_monitor`) and the
`systemd-journal` group membership. It then prints the one firewall command
left to run (allow the hub's IP on port 45880). The hub shows the new host
within a minute. Open `https://192.168.51.33:8443/`; the certificate is signed
by `/etc/didban/pki/ca.crt`.

`didban install hub -h` lists every flag. The named actions stay off; turn them
on as described in [Named actions](actions.md). The manual steps below do the
same thing by hand.

## Manual install

Didban is two processes: the **agent** (a systemd service on the host, with
Docker and `/proc` access) and the **hub** (a container that polls the agent,
stores data, serves the UI and talks to Loki). The old monitoring stack
(Grafana, Alloy, Prometheus) is not touched by any step here; Didban runs next
to it.

Run these steps on risweb as an administrator, from a checkout of this
repository (for `deploy/`). The hub is published on `192.168.51.33:8443` only,
over TLS; Loki publishes no port.

## Steps

1. Create the service user and group.

    ```sh
    sudo groupadd --system didban
    sudo useradd --system --gid didban --no-create-home --shell /usr/sbin/nologin didban
    ```

2. Build the image from the root of the checkout and install the binary from
    it. The `didban:local` tag is what this step and the compose file's default
    image both use. The build pulls the `oven/bun`, `golang` and
    `gcr.io/distroless/static-debian12` base images and downloads the npm and
    Go modules, so it needs network access to those registries.

    ```sh
    docker build -t didban:local --build-arg VERSION=... .
    docker create --name didban-extract didban:local
    docker cp didban-extract:/didban /tmp/didban && docker rm didban-extract
    sudo install -m 0755 /tmp/didban /usr/local/bin/didban
    ```

3. Create the certificates. The CA key never leaves `/etc/didban/pki`.

    ```sh
    # /etc/didban is traversable by the didban group; pki stays root-only.
    sudo install -d -o root -g didban -m 0750 /etc/didban
    sudo install -d -o root -g root -m 0700 /etc/didban/pki
    sudo install -d -o 65532 -g 65532 -m 0750 /etc/didban/hub
    sudo /usr/local/bin/didban keys init -out /etc/didban/pki -hub-ip 192.168.51.33 -agent risweb -agent risdb=10.0.200.42
    # pki is root-only 0700, so every source below is an absolute path.
    PKI=/etc/didban/pki
    # Hub container (uid 65532) reads /etc/didban/hub through its bind mount.
    sudo install -o 65532 -g 65532 -m 0644 $PKI/ca.crt $PKI/hub-web.crt $PKI/hub-client.crt /etc/didban/hub/
    sudo install -o 65532 -g 65532 -m 0600 $PKI/hub-web.key $PKI/hub-client.key /etc/didban/hub/
    # Agent (user didban).
    sudo install -o root -g didban -m 0644 $PKI/ca.crt $PKI/agent-risweb.crt /etc/didban/
    sudo install -o didban -g didban -m 0600 $PKI/agent-risweb.key /etc/didban/
    ```

    Resulting access:

    | Path | Owner:group | Mode | Read by |
    | --- | --- | --- | --- |
    | `/etc/didban` | root:didban | 0750 | didban (traverse) |
    | `/etc/didban/pki` (CA key) | root:root | 0700 | root only |
    | `/etc/didban/ca.crt`, `agent-risweb.crt` | root:didban | 0644 | agent |
    | `/etc/didban/agent-risweb.key` | didban:didban | 0600 | agent |
    | `/etc/didban/agent.json` | root:didban | 0640 | agent |
    | `/etc/didban/hub` | 65532:65532 | 0750 | hub container |
    | `/etc/didban/hub/*.key` | 65532:65532 | 0600 | hub container |
    | `/etc/didban/hub/*.crt`, `hub.json` | 65532:65532 | 0644 | hub container |
    | `/etc/didban/compose.env` | root:root | 0600 | root (compose) |
    | `/etc/didban/loki.yaml` | root:root | 0644 | Loki container |

    The hub container's bind mount is made by the Docker daemon, so the access
    that matters there is the mounted directory itself, not its parents.

4. Write the agent config and enable the service.

    Steps 4 to 6 use repo-relative `deploy/...` sources, so run them from the
    root of the checkout. Step 3 uses absolute paths and works from anywhere.

    ```sh
    sudo install -o root -g didban -m 0640 deploy/agent.example.json /etc/didban/agent.json
    sudo cp deploy/didban.tmpfiles.conf /etc/tmpfiles.d/didban.conf
    sudo systemd-tmpfiles --create /etc/tmpfiles.d/didban.conf
    sudo cp deploy/didban-agent.service /etc/systemd/system/
    sudo systemctl daemon-reload
    sudo systemctl enable --now didban-agent
    ```

    `/run/didban` (mode 0750, `didban:didban`) is created by tmpfiles, not by a
    `RuntimeDirectory=` line: systemd would delete and recreate that directory
    on every restart and orphan the hub container's bind mount. The agent only
    replaces its socket file inside the directory, and creates the socket with
    mode 0660 (owner and group `didban`). The hub container reaches it through
    `group_add` with the `didban` group id.

    The agent starts with every check capability switched on in the example
    config. See [Checks](checks.md) before you enable the service, or edit the
    `checks` block first.

5. Write the hub config and persist the group id for compose. An `export` only
    lives in one shell, so it goes in a root-owned env file that every compose
    command below passes with `--env-file`.

    ```sh
    sudo install -o 65532 -g 65532 -m 0644 deploy/hub.example.json /etc/didban/hub/hub.json
    echo "DIDBAN_AGENT_GID=$(getent group didban | cut -d: -f3)" | sudo install -o root -g root -m 0600 /dev/stdin /etc/didban/compose.env
    ```

    `hub.json` lists the agent `risweb` at `unix:/run/didban/agent.sock` and
    maps the Compose projects `afraz-prod`, `scholaratlas-prod` and `didban` to
    the labels Afraz, ScholarAtlas and Didban. To pin another image, add
    `DIDBAN_IMAGE=...` to the env file.

6. Install the Loki config and start the hub and Loki. Compose mounts
    `/etc/didban/loki.yaml`, so the running stack does not depend on the
    checkout's copy.

    ```sh
    sudo install -o root -g root -m 0644 deploy/loki.yaml /etc/didban/loki.yaml
    sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml up -d
    ```

    The image comes from `DIDBAN_IMAGE` (default `didban:local`). Both
    containers rotate their own logs (json-file, 10 MB × 3).

7. Set the admin password (at least 12 characters; it is prompted for twice).

    ```sh
    sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml exec -it hub /didban user set-password -data /data
    ```

8. Open `https://192.168.51.33:8443/` and trust the certificate (it is signed by
    the private CA in `/etc/didban/pki/ca.crt`).

9. Smoke test: run `sudo systemctl restart didban-agent`. Within 30 seconds the
    Overview shows risweb reachable again, without restarting the hub.

## Next steps

- Add the database host: [Add risdb](add-risdb.md).
- Get messages when something breaks: [Telegram alerts](telegram.md).
- Understand and tune the background probes: [Checks](checks.md).
- Let Didban restart a container or run a fixed command (off by default):
  [Named actions](actions.md).
- To remove everything, see [Roll back and uninstall](upgrading.md#roll-back-and-uninstall).
