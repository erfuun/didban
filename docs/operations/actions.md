# Named actions

Operator setup for actions. Running them from the UI is covered in the [user guide](../user-guide/actions.md).

## Overview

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

## Using them

The Actions page appears in the sidebar once an agent offers
actions. Each button opens a confirmation that names exactly what will run and
where; focus starts on Cancel. A run is started with a POST that carries the
session's CSRF token, runs at most once at a time per action, shows its output
while it goes (the agent keeps the first 64 KB), and ends as Done, Failed or
Lost. *Lost* means the hub could no longer reach the agent while it ran, so the
result is unknown. Runs the hub was following when it restarted are followed
again.

## Audit and notice

Every run is stored in the hub database with who started
it (`admin`), when, the action, its exit code, the error if any, its output and
how long it took. The newest 500 finished runs are kept. When a run ends the hub
sends one Telegram message, for example "Restarted afraz-prod/web (by admin) in
3s", with a link to the run. The message never contains output.

## What this adds to the agent

The risweb agent already runs as a member of
the `docker` group, which is root-equivalent through the Docker socket; actions
do not change that. They change what the *agent program* will do when asked
over mTLS: with actions on, a hub that has been compromised can restart those
containers and run those two commands, and nothing else.
