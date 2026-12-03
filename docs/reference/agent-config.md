# Agent configuration

The agent reads one JSON file, given with `didban agent -config PATH`.
Examples: `deploy/agent.example.json` (risweb) and
`deploy/agent.risdb.example.json` (risdb).

```json
{
  "name": "risweb",
  "listen": "unix:/run/didban/agent.sock",
  "proc_root": "/proc",
  "docker": true,
  "actions": false,
  "checks": { "http": true, "systemd": true, "exec": true },
  "tls": {
    "ca": "/etc/didban/ca.crt",
    "cert": "/etc/didban/agent-risweb.crt",
    "key": "/etc/didban/agent-risweb.key"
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
| `checks` | object | no | all off | Which background checks may run; see below |
| `units` | list of strings | no | none | systemd unit patterns to report (globs allowed) |
| `journal` | bool | no | `false` | Serve the logs of the configured `units` |
| `actions` | bool | no | `false` | Serve the compiled-in [named actions](../operations/actions.md) |
| `postgres` | object | no | none | Report PostgreSQL statistics; see below |
| `tls.ca`, `tls.cert`, `tls.key` | path | yes | | The agent's server certificate, its key, and the CA that signs the hub's client certificate |

A `units` entry may contain letters, digits and `@ . _ : * ? -`, up to 128
characters. Only units systemd currently has *loaded* are listed.

## `checks`

Every capability is **off unless written**.

| Key | Needs | Enables |
|---|---|---|
| `http` | nothing | the Afraz and ScholarAtlas health probes |
| `systemd` | read access to the system D-Bus | the deploy runner check |
| `exec` | `docker: true`, and a build without `noexec` | the Django `async_status` and `search_status` checks |
| `postgres` | the `postgres` block | the "PostgreSQL is up" check |
| `backups` | read access to the system D-Bus | the backup units check |
| `rabbitmq` | an object (below) | the ScholarAtlas queue check |

`rabbitmq`:

| Key | Meaning |
|---|---|
| `url` | management API, such as `http://127.0.0.1:15672` |
| `user` | the read-only monitoring account |
| `password_file` | a file holding the password, so it is not in this config |

What each check does, and its thresholds, is in
[Checks](../operations/checks.md).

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
- `checks.exec` or `actions` is true and `docker` is false
- `checks.rabbitmq` is set without `url`, `user` and `password_file`
- the binary was built with `noexec` and `checks.exec` or `actions` is on
- the binary was built with `nojournal` and `journal` is on

See [Build tags](build-tags.md).
