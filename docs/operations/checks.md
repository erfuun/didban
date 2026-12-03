# Checks

Checks are background probes the agent runs on its own schedule. Results appear on the Overview, App, Service and Host pages and feed the *Check failed* alert.

## Enabling checks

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

## RabbitMQ user

Create a monitoring-only account and give the agent its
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

## Thresholds

Queue checks warn at 1,000 waiting messages and fail at
10,000. A queue with messages and no consumers fails, and an empty queue with
no consumers warns. Celery's per-worker `*.pidbox` and `celeryev.*` queues are
ignored. The certificate warns below 14 days and fails below 3. A check whose
result has not been refreshed for three intervals shows as a warning.

## Exit codes

An `exec` check passes on exit code 0 and fails on any other
code, and the last line of its output is the summary. If `async_status` or
`search_status` use other codes for "degraded", the check does not tell them
apart yet.

## What exec means

With `exec` on, the agent can start two fixed commands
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
