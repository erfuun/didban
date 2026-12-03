# Add risdb

Adds the PostgreSQL host `risdb`: its own agent, the **Database** page, and the postgres and backup logs. Do this after [installing on risweb](install.md).

## Quick path

If you installed risweb with `--db risdb=IP`, `/etc/didban/bundles/agent-risdb.tar.gz`
already exists. Copy it to risdb and run
`curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh | sudo sh -s -- agent --bundle agent-risdb.tar.gz`
(see [Install](install.md#quick-install-one-command)). It does steps 2 to 4
below, and prints the firewall command of step 5. Otherwise follow the manual steps.

## Steps

`risdb` runs PostgreSQL and the backup timers, with no Docker. Its agent is a
separate systemd service that reports host load, systemd units, PostgreSQL
statistics and the journald logs of the postgres and backup units. The hub on
risweb polls it over mutual TLS on `10.0.200.42:45880`.

1. **Certificate.** If you ran step 3 of [Install on risweb](install.md) as written, `agent-risdb.crt` and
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

## What the risdb agent can do

 read `/proc`, list the configured systemd units
over D-Bus, run read-only statistics queries as `pg_monitor`, and run
`journalctl` with a fixed argument list. It cannot run `docker exec` (that code
is not in the binary). To remove `journalctl` as well, build with
`TAGS="noexec nojournal"`, which also removes the postgres and backup unit
logs.

## Units

`units` takes glob patterns of unit names. Only units that systemd
currently has loaded are listed. A backup service that an active timer starts
normally stays loaded, because the timer references it; a service nothing
references is unloaded after it finishes, and with it its last result. Check
the Units table on the risdb host page after the first deploy: every backup
service should be listed.

## Backups

The backups check fails when no `afraz-pgbackrest-*` or
`afraz-backup-*` unit exists ("No backups configured"), when a run failed, or
when the newest success is older than 26 hours. systemd forgets when a service
last exited if the host reboots, so after a reboot the age is unknown until the
next run and the check only warns.

## Checks on the Database page

use the same `/v1/checks` as risweb. Its failures raise the
PostgreSQL and Backups [alert rules](../user-guide/alerts.md#rules).
