# Checks

Checks are background probes the agent runs on its own schedule. Results appear on the Overview, App, Service and Host pages and feed the *Check failed* alert.

## Enabling checks

The agent runs health checks itself, on its own schedule, and the hub only reads
the latest results (`GET /v1/checks`). The hub cannot start a check or choose
what one runs. The `checks` block of `agent.json` configures every check, and
nothing runs unless you configure it:

| Key | Needs | Checks it enables |
|---|---|---|
| `http` | nothing | List of HTTP/HTTPS health probes (`id`, `label`, `url`, optional `project`, `service`, `dial_addr`, `interval`), including TLS certificate days to expiry |
| `systemd` | read access to the system D-Bus | `deploy-runner`: every `actions.runner.*` unit is active, every minute |
| `rabbitmq` | a read-only RabbitMQ user | Queue depth and consumers per queue (`id`, `label`, `project`, `url`, `user`, `password_file`, `interval`), every minute by default |
| `exec` | `docker`, and an agent built without the `noexec` tag | List of commands run inside Docker Compose containers (`id`, `label`, `project`, `service`, `argv`, optional `interval`) |
| `postgres` | the `postgres` block | `postgres`: local PostgreSQL `SELECT 1` ping every 30 seconds |
| `backups` | read access to the system D-Bus | `backups`: systemd unit glob patterns (such as `["pgbackrest-*", "backup-*"]`) checked every 5 minutes |

Every endpoint, container name, command and backup unit pattern is defined in
the agent's local `agent.json`, never sent by the hub or browser.

## RabbitMQ user

Create a monitoring-only account and give the agent its
password through a file, so the password is not in `agent.json`:

```sh
sudo docker exec myapp-rabbitmq rabbitmqctl add_user monitoring 'GENERATED-PASSWORD'
sudo docker exec myapp-rabbitmq rabbitmqctl set_user_tags monitoring monitoring
# Read-only on the vhost your app uses (here "/"): configure and write nothing.
sudo docker exec myapp-rabbitmq rabbitmqctl set_permissions -p / monitoring '^$' '^$' '.*'
echo 'GENERATED-PASSWORD' | sudo install -o root -g didban -m 0640 /dev/stdin /etc/didban/rabbitmq.pass
```

Use the real name of the RabbitMQ container and the real vhost. The
`monitoring` tag limits the account to the management API's read-only views,
and the empty configure and write patterns keep it from declaring or
publishing anything. Check it before the first start:
`curl -u monitoring:PASSWORD 'http://127.0.0.1:15672/api/queues?columns=name,messages,consumers'`
must list the work queues.

## Thresholds

Queue checks warn at 1,000 waiting messages and fail at
10,000. A queue with messages and no consumers fails, and an empty queue with
no consumers warns. Celery's per-worker `*.pidbox` and `celeryev.*` queues are
ignored. The certificate warns below 14 days and fails below 3. A check whose
result has not been refreshed for three intervals shows as a warning.

## Exit codes

An `exec` check passes on exit code 0 and fails on any other
code, and the last line of its output is the summary.

## What exec means

With `checks.exec` configured, the agent only runs the exact commands listed in
`agent.json` inside their named containers: no argument comes from the hub, the
UI or the network, output is cut at 16 KB, and only one command runs at a time.
A command that outlives its 60 second limit is abandoned, but Docker cannot
kill an exec process, so it can keep running in the container.

The agent's OS user is in the `docker` group, which already grants root-level
access through the Docker socket. The limits above are what the *agent
program* can do, not what its OS user could do. To rule out command execution
in a binary, build without it:

```sh
docker build -t didban:noexec --build-arg TAGS=noexec .
```

That agent refuses to start with `checks.exec` configured. Use it where
commands must never run, for example on a database host.
