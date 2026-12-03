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
   config. See "Checks" below before you enable the service, or edit the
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

## Adding risdb

`risdb` runs PostgreSQL and the backup timers, with no Docker. Its agent is a
separate systemd service that reports host load, systemd units, PostgreSQL
statistics and the journald logs of the postgres and backup units. The hub on
risweb polls it over mutual TLS on `10.0.200.42:45880`.

1. **Certificate.** If you ran step 3 above as written, `agent-risdb.crt` and
   its key already exist in `/etc/didban/pki`. If risweb was installed with
   only `-agent risweb`, add risdb from the same CA. Nothing already deployed
   changes, and the command refuses to overwrite existing files:

   ```sh
   sudo /usr/local/bin/didban keys add-agent -dir /etc/didban/pki -agent risdb=10.0.200.42
   ```

2. **Binary.** Build without command execution and copy it through the jump
   host. risdb needs `journalctl`, so only `noexec` is set:

   ```sh
   docker build -t didban:risdb --build-arg TAGS=noexec .
   docker create --name didban-extract didban:risdb
   docker cp didban-extract:/didban /tmp/didban-risdb && docker rm didban-extract
   scp -J riswb@192.168.51.33 /tmp/didban-risdb risdb@10.0.200.42:/tmp/didban
   ```

   On risdb: `sudo install -m 0755 /tmp/didban /usr/local/bin/didban`.

3. **User, groups and files** (on risdb):

   ```sh
   sudo groupadd --system didban
   sudo useradd --system --gid didban --no-create-home --shell /usr/sbin/nologin didban
   sudo usermod -aG systemd-journal didban
   sudo install -d -o root -g didban -m 0750 /etc/didban
   ```

   Copy `ca.crt`, `agent-risdb.crt` (mode 0644) and `agent-risdb.key` (owner
   `didban`, mode 0600) from `/etc/didban/pki` on risweb into `/etc/didban`,
   then install the config and unit from the checkout:

   ```sh
   sudo install -o root -g didban -m 0640 deploy/agent.risdb.example.json /etc/didban/agent.json
   sudo cp deploy/didban-agent-risdb.service /etc/systemd/system/didban-agent.service
   ```

4. **PostgreSQL role.** The agent connects over the local socket as the OS user
   `didban`, so peer authentication maps it to a role of the same name. The
   role can read statistics and nothing else (no table data):

   ```sh
   sudo -u postgres psql -c "CREATE ROLE didban LOGIN" -c "GRANT pg_monitor TO didban"
   ```

5. **Firewall.** Let only risweb reach the agent:

   ```sh
   sudo ufw allow from 10.0.200.41 to any port 45880 proto tcp
   ```

6. **Start it**, then tell the hub about it. In `/etc/didban/hub/hub.json` on
   risweb add `{ "name": "risdb", "address": "tcp:10.0.200.42:45880" }` to
   `agents` and restart the hub:

   ```sh
   sudo systemctl daemon-reload && sudo systemctl enable --now didban-agent       # on risdb
   sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml restart hub   # on risweb
   ```

   Within a minute a **Database** page appears in the sidebar, `risdb` shows
   under Hosts, and the postgres and backup units are selectable in Logs.

What the risdb agent can do: read `/proc`, list the configured systemd units
over D-Bus, run read-only statistics queries as `pg_monitor`, and run
`journalctl` with a fixed argument list. It cannot run `docker exec` (that code
is not in the binary). To remove `journalctl` as well, build with
`TAGS="noexec nojournal"`, which also removes the postgres and backup unit
logs.

**Units.** `units` takes glob patterns of unit names. Only units that systemd
currently has loaded are listed. A backup service that an active timer starts
normally stays loaded, because the timer references it; a service nothing
references is unloaded after it finishes, and with it its last result. Check
the Units table on the risdb host page after the first deploy: every backup
service should be listed.

**Backups.** The backups check fails when no `afraz-pgbackrest-*` or
`afraz-backup-*` unit exists ("No backups configured"), when a run failed, or
when the newest success is older than 26 hours. systemd forgets when a service
last exited if the host reboots, so after a reboot the age is unknown until the
next run and the check only warns.

**Checks on the Database page** use the same `/v1/checks` as risweb. Nothing
alerts until the Telegram milestone.

## Telegram alerts

Didban tells you on Telegram when something breaks, and once a day that it is
still alive. Nothing is sent until you set it up, and nothing about it needs a
restart: it is all in **Settings** in the UI.

1. **Create a bot.** In Telegram, talk to `@BotFather`, send `/newbot` and keep
   the token it gives you (it looks like `123456789:AAH...`).
2. **Choose where messages go.** Add the bot to a chat or group. During the
   trial, use a **separate chat or topic**, so alerts do not duplicate the
   ones you already get from Grafana and the backup bot. To find the chat ID,
   send the bot a message and open
   `https://api.telegram.org/bot<TOKEN>/getUpdates`: the `chat.id` is a number
   (negative for groups). For a topic in a group, the thread ID is the
   `message_thread_id` of a message sent in it.
3. **Set the links.** In `/etc/didban/hub/hub.json` set `public_url` to where
   you open the UI (`https://192.168.51.33:8443`) so every message links to the
   exact view. Without it messages carry no links, and the hub logs a warning.
   Optionally set `timezone` (an IANA name, default `UTC`) and `heartbeat_at`
   (`HH:MM`, default `08:00`) for the daily summary, then restart the hub.
4. **Fill in Settings → Telegram**: turn alerts on, paste the token, the chat
   ID and the thread ID if any, **Save**, then **Send test message**. The result
   says whether the message went direct or through a proxy, and why it failed
   if it did.

If risweb cannot reach `api.telegram.org`, put a proxy in the Proxy field
(`http://`, `https://` or `socks5://`). The API base can be changed too, for
example `https://tapi.bale.ai`. The hub container needs outbound HTTPS to
whichever it uses.

**What is sent.** One message when an alert fires and one when it recovers, a
reminder at most every 2 hours while it still fires, and alerts that fire
together share one message. A message has a one-line title and a link, and
never log text.

| Rule | Fires when (defaults, all editable in Settings) |
|---|---|
| Service down | a container is not running, or unhealthy, for 1 min |
| Restart loop | 3 restarts in 10 min |
| New or returning error | an error group is created or comes back after being resolved |
| Error burst | one error group logs 20 events in 5 min |
| Check failed | a check fails twice in a row |
| Disk nearly full | a mount is at least 85 % used (clears below 80 %) |
| Low memory | under 10 % available for 5 min |
| High load | 5-minute load above 1.5 × vCPUs for 10 min |
| Agent lost | the hub cannot reach an agent for 2 min |
| PostgreSQL | down; connections at 80 % of the maximum; a transaction open 15 min |
| Backups | a backup unit failed; no successful backup in 26 h (only when backup units exist) |
| TLS certificate | the Afraz certificate expires within 21 days |

When an agent is lost, nothing else is reported for that host: what it last
said is out of date. Containers that are meant to exit, such as migration jobs,
would trip "service down"; list them as `project/service` under "Services the
service-down rule skips".

**Mutes.** On the **Alerts** page, mute a rule for 1 hour or 1 day, or one
firing alert until it resolves. A muted alert still shows as firing, but sends
nothing, not even its recovery. A mute that lasts until the alert resolves ends
when the alert does.

**Daily summary.** At 08:00 (`heartbeat_at`) a short message lists hosts and
services reporting, firing alerts, the state of the backups (including "No
backups configured") and new errors. If it does not arrive, Didban itself is
down. After a restart the summary is still sent once for that day, up to two
hours late.

Things to know:

- The bot token and any proxy password are stored in the hub's database on its
  data volume, in the clear. They are never shown again after saving and never
  appear in an API answer or a log, but anyone who can read the volume, or its
  backups, can read them. Revoke the token with `@BotFather` if the volume is
  ever exposed.
- Firing alerts and their recoveries survive a hub restart. The windows behind
  "restart loop" and "error burst" and the queue of new-error notices do not,
  so after a restart those two rules start counting from zero.
- A new error group is only announced if the error is under 10 minutes old, so
  a backfill or a replay after an outage does not flood the chat. It still
  appears on the Errors page.
- If Telegram is unreachable the hub retries with a growing pause (1 to 10
  minutes) and sends everything that is due in one message once it works.

## Checks

The agent runs the risweb health checks itself, on its own schedule, and the
hub only reads the latest results (`GET /v1/checks`). The hub cannot start a
check or choose what one runs. The `checks` block of `agent.json` switches
whole capabilities on, and every one is off unless you write it:

| Key | Needs | Checks it enables |
|---|---|---|
| `http` | nothing | `afraz-http` (https://ris.ui.ac.ir/health/ via 127.0.0.1:443, with the certificate's days to expiry) and `scholaratlas-http` (http://127.0.0.1:8001/health/), every minute |
| `systemd` | read access to the system D-Bus | `deploy-runner`: every `actions.runner.*` unit is active, every minute |
| `rabbitmq` | a read-only RabbitMQ user | `scholaratlas-queues`: depth and consumers per queue, every minute |
| `exec` | `docker`, and an agent built without the `noexec` tag | `afraz-async` (`python manage.py async_status --check --ping` in `afraz-prod/celery-beat`, every 5 minutes) and `afraz-search` (`python manage.py search_status` in `afraz-prod/web`, every 15 minutes) |

The endpoints, container names and commands are compiled into the agent. The
config cannot change them.

**RabbitMQ user.** Create a monitoring-only account and give the agent its
password through a file, so the password is not in `agent.json`:

```sh
sudo docker exec scholaratlas-rabbitmq rabbitmqctl add_user monitoring 'GENERATED-PASSWORD'
sudo docker exec scholaratlas-rabbitmq rabbitmqctl set_user_tags monitoring monitoring
# Read-only on the vhost ScholarAtlas uses (here "/"): configure and write nothing.
sudo docker exec scholaratlas-rabbitmq rabbitmqctl set_permissions -p / monitoring '^$' '^$' '.*'
echo 'GENERATED-PASSWORD' | sudo install -o root -g didban -m 0640 /dev/stdin /etc/didban/rabbitmq.pass
```

Use the real name of the RabbitMQ container and the real vhost. The
`monitoring` tag limits the account to the management API's read-only views,
and the empty configure and write patterns keep it from declaring or
publishing anything. Check it before the first start:
`curl -u monitoring:PASSWORD 'http://127.0.0.1:15672/api/queues?columns=name,messages,consumers'`
must list the work queues.

**Thresholds.** Queue checks warn at 1,000 waiting messages and fail at
10,000. A queue with messages and no consumers fails, and an empty queue with
no consumers warns. Celery's per-worker `*.pidbox` and `celeryev.*` queues are
ignored. The certificate warns below 14 days and fails below 3. A check whose
result has not been refreshed for three intervals shows as a warning.

**Exit codes.** An `exec` check passes on exit code 0 and fails on any other
code, and the last line of its output is the summary. If `async_status` or
`search_status` use other codes for "degraded", the check does not tell them
apart yet.

**What exec means.** With `exec` on, the agent can start two fixed commands
inside two named containers: no argument comes from the hub, the UI or the
network, output is cut at 16 KB, and only one command runs at a time. A command
that outlives its 60 second limit is abandoned, but Docker cannot kill an exec
process, so it can keep running in the container.

The agent's OS user is in the `docker` group, which already grants root-level
access through the Docker socket. The limits above are what the *agent
program* can do, not what its OS user could do. To rule out command execution
in a binary, build without it:

```sh
docker build -t didban:noexec --build-arg TAGS=noexec .
```

That agent refuses to start with `checks.exec` on. Use it where commands must
never run, for example on `risdb`.

## Actions

Named actions are the only thing that lets Didban change anything on a host.
They are off unless the agent config says `"actions": true` (it also needs
`"docker": true`, and an agent built with the `noexec` tag refuses to start with
it). Leave it off on `risdb`.

With it on, the agent serves a fixed list compiled into the binary. The hub and
the browser can only send an action's id; what runs is decided by the agent:

| Action | What it does |
|---|---|
| `afraz-restart-web`, `afraz-restart-celery-worker` | restart that container (Docker waits 30 s for it to stop, then kills it) |
| `afraz-search-reindex` | `python manage.py search_reindex` in `afraz-prod/web` |
| `afraz-sync-scholaratlas-isi` | `python manage.py sync_scholaratlas --source isi` in `afraz-prod/celery-worker` |
| `scholaratlas-restart-<service>` | restart one ScholarAtlas worker: `worker`, `worker-isc`, `worker-scopus`, `worker-isc-control`, `worker-isi`, `worker-jcr`, `worker-scholar`, `worker-pipeline` |

There are no free arguments: every variant of a command is its own action.
To add one, add a line to `internal/agent/actions/catalog.go` and rebuild the
agent. Force-recreating a service (`compose up -d --force-recreate`) is not
included, because it needs the Compose files and the `/srv/*` deploy roots
that Didban never reads.

**Using them.** The Actions page appears in the sidebar once an agent offers
actions. Each button opens a confirmation that names exactly what will run and
where; focus starts on Cancel. A run is started with a POST that carries the
session's CSRF token, runs at most once at a time per action, shows its output
while it goes (the agent keeps the first 64 KB), and ends as Done, Failed or
Lost. *Lost* means the hub could no longer reach the agent while it ran, so the
result is unknown. Runs the hub was following when it restarted are followed
again.

**Audit and notice.** Every run is stored in the hub database with who started
it (`admin`), when, the action, its exit code, the error if any, its output and
how long it took. The newest 500 finished runs are kept. When a run ends the hub
sends one Telegram message, for example "Restarted afraz-prod/web (by admin) in
3s", with a link to the run. The message never contains output.

**What this adds to the agent.** The risweb agent already runs as a member of
the `docker` group, which is root-equivalent through the Docker socket; actions
do not change that. They change what the *agent program* will do when asked
over mTLS: with actions on, a hub that has been compromised can restart those
containers and run those two commands, and nothing else.

## Rollback

```sh
sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml down   # add -v to also delete the data and Loki volumes
sudo systemctl disable --now didban-agent
```

Nothing else changed on the host except `/etc/didban`, `/run/didban`,
`/etc/tmpfiles.d/didban.conf`, the unit file and the binary; remove them to
fully uninstall. The old monitoring stack was never touched.
