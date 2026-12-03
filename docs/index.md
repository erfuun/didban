---
title: Didban documentation
hide:
  - navigation
  - toc
---

# Didban

**Know what broke, and why.** Didban is a small, friendly monitoring app for a
handful of servers. One web UI answers four questions without a query
language, and it runs next to an existing Grafana/Prometheus stack instead of
replacing it.

<div class="grid cards" markdown>

- **Is everything up?**

    The [Overview](user-guide/overview.md) shows every app, service and host,
    green or red, plus background checks.

- **What broke?**

    [Errors](user-guide/errors.md) groups log errors and tracebacks by cause.

- **What is this app doing?**

    [Logs](user-guide/logs.md) are searchable, live or past, with no LogQL.

- **How loaded are the servers?**

    [Hosts](user-guide/hosts.md) charts CPU, load, memory and disk per host
    and per container.

</div>

![The Didban overview: status banner, four summary tiles and the host card.](assets/overview.png)

## Find your way

<div class="grid cards" markdown>

- **New here?**

    Read [how Didban works](getting-started/concepts.md), then try the
    [dev stack](getting-started/quick-start.md) on your laptop.

- **Using Didban every day?**

    The [user guide](user-guide/index.md) walks through each page of the UI.

- **Installing or running it?**

    [Operations](operations/index.md) covers install, adding a database host,
    Telegram alerts, checks, named actions, upgrades and troubleshooting.

- **Looking something up?**

    [Reference](reference/index.md) has every config key, command, API
    endpoint and build tag.

</div>

## At a glance

| | |
|---|---|
| What it is | One Go binary with two modes (`agent` and `hub`), plus Loki for log storage |
| Where it runs | `agent` as a systemd service on each host; `hub` as a container |
| Who uses it | One operator, one admin password |
| How it alerts | Telegram, with a link to the exact view |
| What it can change | Nothing, unless you turn on [named actions](operations/actions.md) |
| Licence and source | [github.com/erfuun/didban](https://github.com/erfuun/didban) |
