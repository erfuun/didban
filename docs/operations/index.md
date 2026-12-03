# Operations

Everything you need to install, run and look after Didban on real hosts.

!!! info "Who this is for"
    The administrator of the hosts. The steps assume `sudo`, Docker with
    Compose and systemd. The examples use the hosts of the first deployment:
    `risweb` (application host, `192.168.51.33`) and `risdb` (database host,
    `10.0.200.42`). Replace names and addresses with yours.

## Order of work

1. [**Install on risweb**](install.md): service user, binary, certificates,
   agent, hub and Loki, password.
2. [**Add risdb**](add-risdb.md): the PostgreSQL host's own agent (optional).
3. [**Telegram alerts**](telegram.md): bot, chat, links, test message.
4. [**Checks**](checks.md): switch the background probes on, create the
   RabbitMQ account.
5. [**Named actions**](actions.md): optional, off by default.

## Day-two

- [**Upgrade and roll back**](upgrading.md): new versions, backups of the data
  volume, uninstalling.
- [**Troubleshooting**](troubleshooting.md): symptoms and fixes.

## What gets installed where

| Where | What | Runs as |
|---|---|---|
| host | `/usr/local/bin/didban` | the binary |
| host | `didban-agent.service` | systemd, user `didban` |
| host | `/etc/didban/` | config and certificates |
| host | `/run/didban/agent.sock` | the agent's unix socket |
| container | `hub` (published on `192.168.51.33:8443`) | uid 65532 |
| container | `loki` (no published port) | Loki's own user |
| volumes | hub data (SQLite) and Loki data | Docker named volumes |

The old monitoring stack (Grafana, Alloy, Prometheus) is never touched.
