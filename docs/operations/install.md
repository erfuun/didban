# Installing Didban on risweb

Didban is two processes: the **agent** (a systemd service on the host, with
Docker and `/proc` access) and the **hub** (a container that polls the agent,
stores data, serves the UI and talks to Loki). The old monitoring stack
(Grafana, Alloy, Prometheus) is not touched by any step here; Didban runs next
to it.

Run these steps on risweb as an administrator, from a checkout of this
repository (for `deploy/`). The hub is published on `192.168.51.33:8443` only,
over TLS; Loki publishes no port.

1. Create the service user and group.

   ```sh
   sudo groupadd --system didban
   sudo useradd --system --gid didban --no-create-home --shell /usr/sbin/nologin didban
   ```

2. Install the binary (built by `docker build --build-arg VERSION=... .`, or
   copied out of the image).

   ```sh
   docker create --name didban-extract didban:local
   docker cp didban-extract:/didban /tmp/didban && docker rm didban-extract
   sudo install -m 0755 /tmp/didban /usr/local/bin/didban
   ```

3. Create the certificates. The CA key never leaves `/etc/didban/pki`.

   ```sh
   sudo install -d -m 0750 /etc/didban /etc/didban/pki /etc/didban/hub
   sudo /usr/local/bin/didban keys init -out /etc/didban/pki -hub-ip 192.168.51.33 -agent risweb
   cd /etc/didban/pki
   # Hub container (runs as uid 65532).
   sudo cp ca.crt hub-web.crt hub-web.key hub-client.crt hub-client.key /etc/didban/hub/
   sudo chown -R 65532:65532 /etc/didban/hub
   sudo chmod 0600 /etc/didban/hub/*.key
   # Agent (runs as didban).
   sudo cp ca.crt agent-risweb.crt agent-risweb.key /etc/didban/
   sudo chown didban:didban /etc/didban/ca.crt /etc/didban/agent-risweb.*
   sudo chmod 0600 /etc/didban/agent-risweb.key
   ```

4. Write the agent config and enable the service.

   ```sh
   sudo cp deploy/agent.example.json /etc/didban/agent.json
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

5. Write the hub config and export the group id.

   ```sh
   sudo cp deploy/hub.example.json /etc/didban/hub/hub.json
   sudo chown 65532:65532 /etc/didban/hub/hub.json
   export DIDBAN_AGENT_GID=$(getent group didban | cut -d: -f3)
   ```

   `hub.json` lists the agent `risweb` at `unix:/run/didban/agent.sock` and
   maps the Compose projects `afraz-prod`, `scholaratlas-prod` and `didban` to
   the labels Afraz, ScholarAtlas and Didban.

6. Start the hub and Loki.

   ```sh
   docker compose -f deploy/compose.yml up -d
   ```

   The image comes from `DIDBAN_IMAGE` (default `didban:local`).

7. Set the admin password (at least 12 characters; it is prompted for twice).

   ```sh
   docker compose -f deploy/compose.yml exec -it hub /didban user set-password -data /data
   ```

8. Open `https://192.168.51.33:8443/` and trust the certificate (it is signed by
   the private CA in `/etc/didban/pki/ca.crt`).

9. Smoke test: run `sudo systemctl restart didban-agent`. Within 30 seconds the
   Overview shows risweb reachable again, without restarting the hub.

## Rollback

```sh
docker compose -f deploy/compose.yml down          # add -v to also delete the data and Loki volumes
sudo systemctl disable --now didban-agent
```

Nothing else changed on the host except `/etc/didban`, `/run/didban`,
`/etc/tmpfiles.d/didban.conf`, the unit file and the binary; remove them to
fully uninstall. The old monitoring stack was never touched.
