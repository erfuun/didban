# How Didban works

## The pieces

Didban is **one Go binary with two modes**, plus Loki.

```text
                 browser on the LAN
                        │  https://<hub>:8443
┌───────────────────── risweb ─────────────────────────────┐
│  hub (container)                         Loki (container)│
│   UI + API + live tail · login · SQLite ───▶ log storage │
│   log assembler · error grouper                          │
│   alert engine ──▶ Telegram                              │
│        │ unix socket                                     │
│   agent (systemd) : Docker · /proc · systemd · checks    │
└────────┼─────────────────────────────────────────────────┘
         │ mutual TLS
┌────────▼──────────── risdb ──────────────────────────────┐
│  agent (systemd, built without command execution)        │
│  /proc · systemd units · journald · PostgreSQL statistics│
└──────────────────────────────────────────────────────────┘
```

**Agent.** Runs on each host as a systemd service. It reads Docker and
`/proc`, reads systemd units, runs the checks, and serves all of it to the hub
over mutual TLS. Agents never connect out: the hub dials them. That fits a
database host whose firewall only accepts the application host.

**Hub.** A container that polls every agent every 15 seconds, stores metrics,
check results, error groups and alert state in SQLite, pushes log lines to
Loki, decides when to alert, and serves the embedded React UI over TLS.

**Loki.** Used only as log storage and search. It publishes no port; only the
hub talks to it. The browser never sends LogQL: the hub builds queries from
typed filters.

## What is stored where

| Data | Where | Kept for |
|---|---|---|
| Raw host and container samples | hub SQLite | 48 hours |
| 5-minute rollups of those samples | hub SQLite | 30 days |
| Error groups, check results, alerts, runs, the admin account, sessions | hub SQLite | until resolved or pruned (the newest 500 action runs are kept) |
| Log lines | Loki | per `deploy/loki.yaml` (15 days in the shipped config) |
| Telegram token and proxy password | hub SQLite, in the clear | until you change them |

The SQLite file lives in the hub's data directory (`/data` in the container,
a named volume in `deploy/compose.yml`). Migrations run automatically when the
hub starts.

## Words the UI uses

App
:   A Docker Compose *project*, labelled in the hub config (`apps`), for
    example `afraz-prod` shown as **Afraz**.

Service
:   One service of a Compose project, such as `web` or `celery-worker`.
    Running containers of the same service are shown as one.

Host
:   A machine with an agent, such as `risweb` or `risdb`.

Unit
:   A systemd unit that an agent reports (`units` in the agent config). Used
    for the GitHub runner, PostgreSQL and the backup timers.

Check
:   A background probe that the agent runs on its own schedule: an HTTP
    request, a RabbitMQ queue read, a systemd state, or a fixed command run in
    a container. See [Checks](../operations/checks.md).

Error group
:   Log errors that share a cause, found by a *fingerprint*: the exception
    class plus the innermost application frame, or the message with numbers
    and ids normalised. See [Errors](../user-guide/errors.md).

Alert
:   A rule that is firing. One Telegram message is sent when it fires and one
    when it recovers. See [Alerts](../user-guide/alerts.md).

Action
:   A named, fixed operation (such as "Restart web") compiled into the agent.
    Off by default. See [Named actions](../operations/actions.md).

## What Didban will not do

- It has no query language and no dashboard builder.
- It has one admin account: no teams or roles.
- It never opens a free-form shell, Django console or arbitrary command
  runner. One-off investigation stays in SSH.
- It never reads container environment variables, `docker inspect` output or
  deploy secrets files.
- It does not replace your existing monitoring stack; it runs next to it.

The reasoning behind these limits is in the [design spec](../superpowers/specs/2026-11-27-didban-design.md)
and the [security model](../reference/security.md).
