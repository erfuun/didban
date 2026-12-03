# Hub configuration

The hub reads one JSON file, given with `didban hub -config PATH`. A complete
example is `deploy/hub.example.json`.

```json
{
  "listen": "0.0.0.0:8443",
  "data_dir": "/data",
  "loki_url": "http://loki:3100",
  "web_tls": { "cert": "/etc/didban/hub-web.crt", "key": "/etc/didban/hub-web.key" },
  "pki": {
    "ca": "/etc/didban/ca.crt",
    "cert": "/etc/didban/hub-client.crt",
    "key": "/etc/didban/hub-client.key"
  },
  "public_url": "https://192.168.51.33:8443",
  "timezone": "Asia/Tehran",
  "heartbeat_at": "08:00",
  "agents": [{ "name": "risweb", "address": "unix:/run/didban/agent.sock" }],
  "apps": [{ "project": "afraz-prod", "label": "Afraz" }]
}
```

!!! note "Paths are inside the container"
    The hub runs in a container. Paths such as `/etc/didban/hub-web.crt` are
    paths **in the container**, where `/etc/didban/hub` on the host is
    mounted. See [Install on risweb](../operations/install.md).

## Keys

| Key | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `listen` | `host:port` | yes | | Address the hub serves HTTPS on. A wildcard host is fine inside the container; the compose file's port mapping decides what is exposed |
| `data_dir` | path | yes | | Directory of the SQLite database |
| `loki_url` | URL | yes | | Where Loki is reached, such as `http://loki:3100` |
| `web_tls.cert`, `web_tls.key` | path | yes | | The hub's web certificate and key |
| `pki.ca` | path | yes | | CA that signs the agents' certificates |
| `pki.cert`, `pki.key` | path | yes | | The hub's client certificate and key, used to dial agents |
| `agents` | list | no | none | Agents to poll; see below |
| `apps` | list | no | none | Compose project to label; see below |
| `app_roots` | list of strings | no | `["/app/"]` | Path prefixes that count as *your code* when grouping errors and showing tracebacks |
| `group_access_500` | list of strings | no | `["scholaratlas-prod"]` | Compose projects whose plain HTTP **500** access-log lines are grouped as errors. Use it for apps that log no traceback for a 500. For every other project a 500 access line is skipped (the app's own traceback is the error), while 502 and above are always grouped |
| `initial_backfill` | duration string | no | `"1h"` | How far back logs are read the first time the hub sees a stream |
| `public_url` | URL | no | | Where you open the UI, used for links in Telegram messages. Must look like `https://host:port`, with no path, query, user or fragment. Without it, messages carry no links |
| `timezone` | IANA name | no | `UTC` | Zone in which `heartbeat_at` is read |
| `heartbeat_at` | `HH:MM` | no | `08:00` | Time of the daily summary |

Durations are strings such as `"1h"` or `"30m"`.

### `agents`

| Key | Rule |
|---|---|
| `name` | lowercase letter first, then lowercase letters, digits or `-`, at most 32 characters; unique |
| `address` | `unix:/absolute/path` or `tcp:host:port` |

### `apps`

| Key | Meaning |
|---|---|
| `project` | the Docker Compose project name |
| `label` | the name shown in the UI |

A project not listed is still monitored; it just shows its project name.

### `app_roots`

When an error has a Python traceback, the group's fingerprint uses the
innermost frame whose file path starts with one of these prefixes, and the
UI highlights those frames as *your code*.

## What is not in the config

- **Alert thresholds, Telegram token, chat ID, proxy and the password** are
  edited in the UI ([Settings](../user-guide/settings.md)) and stored in the
  hub's database.
- **How often checks run** is compiled into the agent.
