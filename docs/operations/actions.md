# Named actions

Operator setup for actions. Running them from the UI is covered in the [user guide](../user-guide/actions.md).

## Overview

Named actions are the only thing that lets Didban change anything on a host.
They are off unless the agent config lists entries under `"actions"` (it also
needs `"docker": true`, and an agent built with the `noexec` tag refuses to
start with any actions configured). Leave `"actions"` empty or omitted on hosts
that should remain read-only, such as database hosts.

With actions configured, the agent serves only the list defined in its own
`agent.json`. The hub and the browser can only send an action's `id`; what runs
is decided by the agent:

```json
"actions": [
  {
    "id": "app-restart-web",
    "label": "Restart web",
    "project": "myapp",
    "service": "web",
    "kind": "restart"
  },
  {
    "id": "app-search-reindex",
    "label": "Rebuild search index",
    "project": "myapp",
    "service": "web",
    "kind": "exec",
    "argv": ["python", "manage.py", "search_reindex"]
  }
]
```

There are no free arguments: every variant of a command is its own action.
A `restart` action restarts that container (Docker waits 30 s for it to stop,
then kills it); an `exec` action runs `argv` inside the container.
Force-recreating a service (`compose up -d --force-recreate`) is not included,
because it needs the Compose files and deploy roots that Didban never reads.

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
sends one Telegram message, for example "Restarted myapp/web (by admin) in
3s", with a link to the run. The message never contains output.

## What this adds to the agent

An agent with `"docker": true` already runs as a member of
the `docker` group, which is root-equivalent through the Docker socket; actions
do not change that. They change what the *agent program* will do when asked
over mTLS: with actions configured, a hub that has been compromised can only
restart those configured containers and run those configured commands, and
nothing else.
