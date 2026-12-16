# Agent configuration

The agent reads one JSON file, given with `didban agent -config PATH`.
Examples: `deploy/agent.example.json` (Docker host) and
`deploy/agent.db.example.json` (database host).

```json
{
  "name": "web",
  "listen": "unix:/run/didban/agent.sock",
  "proc_root": "/proc",
  "docker": true,
  "actions": [],
  "checks": {
    "http": [
      {
        "id": "app-http",
        "label": "App health",
        "project": "myapp",
        "service": "web",
        "url": "https://app.example.com/health/",
        "dial_addr": "127.0.0.1:443"
      }
    ],
    "systemd": true
  },
  "tls": {
    "ca": "/etc/didban/ca.crt",
    "cert": "/etc/didban/agent-web.crt",
    "key": "/etc/didban/agent-web.key"
  }
}
```

## Keys

| Key | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `name` | string | yes | | The agent's name. Same rule as the hub's agent names: `^[a-z][a-z0-9-]{0,31}$`. It must match the name in the hub's `agents` list |
| `listen` | address | yes | | `unix:/absolute/path` or `tcp:host:port` |
| `proc_root` | path | no | `/proc` | Where `/proc` is mounted (the dev stack uses `/host/proc`) |
| `docker` | bool | no | `false` | Collect containers and logs from Docker |
| `checks` | object | no | all off | Which background checks run; see below |
| `units` | list of strings | no | none | systemd unit patterns to report (globs allowed) |
| `journal` | bool | no | `false` | Serve the logs of the configured `units` |
| `actions` | list of objects | no | none | [Named actions](../operations/actions.md) allowed on this host |
| `postgres` | object | no | none | Report PostgreSQL statistics; see below |
| `tls.ca`, `tls.cert`, `tls.key` | path | yes | | The agent's server certificate, its key, and the CA that signs the hub's client certificate |

A `units` entry may contain letters, digits and `@ . _ : * ? -`, up to 128
characters. Only units systemd currently has *loaded* are listed.

## `checks`

Every check is **off unless configured**.

| Key | Type | Needs | Enables |
|---|---|---|---|
| `http` | list of objects | nothing | HTTP/HTTPS health and certificate probes (`id`, `label`, `url`, optional `project`, `service`, `dial_addr`, `interval`) |
| `systemd` | bool | read access to the system D-Bus | the deploy runner check (`actions.runner.*`) |
| `exec` | list of objects | `docker: true`, and a build without `noexec` | commands run inside Compose containers (`id`, `label`, `project`, `service`, `argv`, optional `interval`) |
| `postgres` | bool | the `postgres` block | the "PostgreSQL is up" check |
| `backups` | list of strings | read access to the system D-Bus | backup unit glob patterns (such as `["pgbackrest-*", "backup-*"]`) |
| `rabbitmq` | object | management API credentials | RabbitMQ queue depth and consumer check |

`rabbitmq`:

| Key | Default | Meaning |
|---|---|---|
| `id` | `rabbitmq-queues` | check identifier |
| `label` | `RabbitMQ queues` | display label |
| `project` | | optional Compose project |
| `url` | | management API, such as `http://127.0.0.1:15672` |
| `user` | | the read-only monitoring account |
| `password_file` | | a file holding the password, so it is not in this config |
| `interval` | `1m` | probe interval |

What each check does, and its thresholds, is in
[Checks](../operations/checks.md).

## `actions`

Each entry in `actions` has:

| Key | Required | Meaning |
|---|---|---|
| `id` | yes | unique action identifier (`^[a-z0-9][a-z0-9-]{0,63}$`) |
| `label` | yes | button label in the UI |
| `project` | yes | Docker Compose project name |
| `service` | yes | Docker Compose service name |
| `kind` | yes | `"restart"` or `"exec"` |
| `argv` | for `exec` | command and arguments to run inside the container (forbidden for `restart`) |
| `timeout` | no | duration string such as `"10m"` (defaults: `2m` for `restart`, `30m` for `exec`) |

## `postgres`

| Key | Default | Rule |
|---|---|---|
| `socket_dir` | `/var/run/postgresql` | absolute path of the unix socket directory |
| `port` | `5432` | part of the socket file name |
| `user` | `didban` | a plain name: `^[A-Za-z_][A-Za-z0-9_$-]{0,62}$` |
| `database` | `postgres` | same rule |

The agent connects over the local socket as this OS user, so peer
authentication maps it to a role of the same name with `pg_monitor`.

## Rules between keys

The agent refuses to start if:

- `checks.postgres` is true and there is no `postgres` block
- `journal` is true and `units` is empty
- `checks.exec` or `actions` is non-empty and `docker` is false
- `checks.rabbitmq` is set without `url`, `user` and `password_file`
- any check or action has an invalid or duplicate `id`
- the binary was built with `noexec` and `checks.exec` or `actions` is non-empty
- the binary was built with `nojournal` and `journal` is on

See [Build tags](build-tags.md).
