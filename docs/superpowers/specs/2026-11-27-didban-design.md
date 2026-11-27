# Didban: a monitoring app for the risweb/risdb servers

Status: approved by the operator (2026-11-27). M1 plan: `docs/superpowers/plans/2026-11-27-didban-m1.md`.
Name: **Didban** (دیده‌بان, "watchman").

## 1. Intent

The operator runs two production apps, **Afraz** (Django BPMS) and **ScholarAtlas**
(Django crawler with Celery workers and RabbitMQ), on one application host (`risweb`),
backed by a PostgreSQL host (`risdb`). A full monitoring stack is installed
(Beszel, Uptime Kuma, Prometheus, Grafana, Loki, Alloy), but the operator does not use
most of it: Grafana and its log views are too complicated, each tool has its own UI,
and every UI needs an SSH tunnel. In practice the operator SSHes in and runs commands.

Didban is one friendly web app that answers, in plain language and without a query
language, the questions the operator asks every day:

- **Is everything up?** Every service of every app, both hosts, green or red.
- **What broke?** Errors grouped by cause, with the full traceback one click away.
- **What is this app doing?** Logs for one app or service, searchable, live or past.
- **How loaded are the servers?** CPU, memory, disk, load, per host and per container.
- **Are the background parts healthy?** Celery, Beat, search, queues, backups, runner.

And it tells the operator on **Telegram** when something breaks while nobody is looking.

It runs **alongside** the existing stack. Nothing is removed until Didban has proven
itself; migrating off the old tools is a later, separate decision.

## 2. Who uses it and for what

One operator (the developer who also runs production). Everyday jobs, taken from the
commands they actually run on the server today:

| Job | What they run today | Didban replaces it with |
|---|---|---|
| Service status | `afraz ps`, `docker ps --format … \| grep scholaratlas` | Overview and Project pages |
| Deployed version | `cat /srv/*/current/REVISION` | Revision shown per app |
| Deploy runner | `systemctl status 'actions.runner.*'` | Runner status on Overview |
| Server load | `free -h`, `nproc`, Beszel | Hosts page |
| Logs | `afraz logs -f --tail=200 web`, `docker logs --since … --until … <c>` | Logs page |
| Finding bugs | reading tracebacks in raw logs, Grafana Explore | Errors page |
| Health checks | `async_status --check --ping`, `search_status`, `curl … /health/`, `rabbitmqctl list_queues` | Checks, run on a schedule |
| Actions (phase 2) | `restart web`, `up -d --force-recreate worker-jcr`, `sync_scholaratlas`, `search_reindex` | Named action buttons |
| One-off investigation | `manage.py shell -c "…"`, `shell < diagnose_*.py` | **Stays in SSH** (never in Didban) |

## 3. Goals, non-goals, anti-goals

**Goals**
- A first screen that answers "is anything wrong right now?" in under five seconds.
- Logs and errors that a person can read without learning LogQL or Grafana.
- Telegram alerts that are few, specific and actionable, with a link to the exact view.
- Small and independent: one Go binary (hub and agent modes) plus Loki. No Grafana,
  Prometheus, Alloy, Beszel or Kuma dependency.
- Covers `risweb` (both apps, all containers) and `risdb` (host, PostgreSQL, backups)
  in the first version.

**Non-goals (v1)**
- Multiple users, roles, or teams. One admin account.
- A dashboard builder, custom panels, plugins, or a query language exposed to the user.
- Application instrumentation (Prometheus client libraries, tracing, APM).
- Internet or off-LAN access.
- A free-form shell, Django console, or arbitrary command runner. Ever.
- Replacing the database backup alerting already in `deploy/db-backup/` (Didban
  shows backup state; the existing timers keep sending their own alerts).

**Anti-goals (a failure even if it technically works)**
- It turns into another Grafana: a screen you need a manual to read.
- Noisy alerts that get muted and ignored.
- A heavy dependency tree ("junky code" bundled in).
- It can damage production in phase 1, or a compromised page gives root on the host.
- It leaks production secrets (container environment, `.env.production`, tokens).

## 4. Environment (facts from the Afraz repo and the operator's history)

Source of truth: `arfaz-ui/docs/infrastructure/servers.md` and `hosts.md`.

| | Application host `risweb` | Database host `risdb` |
|---|---|---|
| LAN | `192.168.51.33/23` | `192.168.51.34/23` (firewall accepts nothing from LAN) |
| Private /30 link | `10.0.200.41` | `10.0.200.42` |
| OS | Ubuntu 24.04, 32 vCPU, 62 GiB | Ubuntu 24.04, 16 vCPU, 31 GiB |
| Runs | Docker; compose projects `afraz-prod`, `scholaratlas-prod`, `afraz-monitoring`; GitHub self-hosted runners (systemd) | PostgreSQL 16 (`postgresql@16-main.service`, not Docker), pgBackRest systemd timers, `postgres_exporter`, Beszel agent |
| Firewall | UFW default deny in; **Docker-published ports bypass UFW** | UFW default deny in; allows only `10.0.200.41` (22, 5432, 9187, 45876) |
| Reach | SSH `riswb@192.168.51.33` | SSH only via jump: `ssh -J riswb@192.168.51.33 risdb@10.0.200.42` |

Apps on `risweb`:

- **Afraz** (`afraz-prod`): `web` (gunicorn), `celery-worker`, `celery-beat`, `nginx`,
  `redis`, `elasticsearch`, `clamav`. Image tag `afraz:<commit-sha>`. Health:
  `https://192.168.51.33/health/` (liveness only). Deeper checks:
  `python manage.py async_status --check --ping` (in `celery-beat`),
  `python manage.py search_status` (in `web`). Logs to stderr in the format
  `{asctime} {levelname} {name} {message}`; a 500 logs `ERROR django.request Internal
  Server Error: <path>` followed by a multi-line traceback. Gunicorn access and error
  logs go to stdout/stderr; a worker timeout logs `WORKER TIMEOUT`.
- **ScholarAtlas** (`scholaratlas-prod`): `web` (gunicorn, `127.0.0.1:8001`, `/health/`),
  `api`, `rabbitmq` (management on `127.0.0.1:15672`), `beat`, and workers `worker`,
  `worker-isc`, `worker-scopus`, `worker-isc-control`, `worker-isi`, `worker-jcr`,
  `worker-scholar`, `worker-pipeline`. Image tag `scholaratlas:<commit-sha>` (set by
  its `deploy/docker/deploy.sh`). Every service sets json-file logging `10m × 3`.
  **ScholarAtlas production settings define no `LOGGING`**, so with `DEBUG=False`
  Django sends request tracebacks only to `mail_admins` and nothing reaches stderr.
  Celery task tracebacks do reach the worker logs. See §13, prerequisite P1.

Telegram today: the backup scripts use a configurable `BOT_API_BASE`
(`https://api.telegram.org`, or `https://tapi.bale.ai` for Bale). Whether `risweb`
can reach `api.telegram.org` directly is **not confirmed** (open question Q1).

## 5. Approaches considered

**A. One binary on `risweb`.** A single process reads the local Docker socket and
`/proc`, ships logs, runs checks, alerts and serves the UI. Simplest, but cannot see
`risdb`, which the operator wants in v1.

**B. Hub plus an agent on each host. (Chosen.)** A hub on `risweb` stores data,
groups errors, alerts and serves the UI. A small agent on each host collects. Costs a
second deploy target, but covers `risdb` from day one and keeps host privileges out
of the web-facing process.

**C. Hub reaching hosts over SSH.** No agents; the hub logs in and runs commands.
Rejected: fragile parsing of command output, the hub would hold SSH keys to both
hosts, and log streaming over SSH is poor.

The operator picked B by asking for `risdb` in the first version.

## 6. Decisions

Decided by the operator:

- Approach B (hub + agents), `risweb` and `risdb` both in v1.
- Backend in **Go**. Frontend in **React + TypeScript**, tooling via **Bun**
  (package manager, bundler, dev server, `bun fmt`, `bun check`; `bun lint` if the
  installed Bun ships it, otherwise oxlint).
- **TanStack Router** (typed URL search params: every view is a link) and
  **TanStack Query** (polling and caching). No Next.js, no TanStack Start, no SSR.
- **Loki** is the only outside component, used purely as log storage and search.
- Power: **phase 1 read-only behaviour; phase 2 adds a fixed list of named actions**
  with confirm and audit. No free-form shell.
- Alerts go to **Telegram**.
- Runs alongside the existing monitoring stack; nothing is removed in this project.

Proposed by Claude (the operator can override; marked "my call"):

- **Storage:** embedded **SQLite** in the hub (pure-Go driver `modernc.org/sqlite`, no
  cgo, WAL mode) for metrics history, check results, error groups, alert state, the
  admin account, sessions, cursors and the audit log. Loki holds log lines only.
  Retention: raw samples 48 h, 5-minute rollups 30 days; logs 15 days in Loki (same as
  today). *My call.*
- **One binary, two modes:** `didban hub` and `didban agent`, plus admin
  subcommands (`didban user set-password`, `didban keys …`). The UI is built by Bun
  and embedded with `go:embed`. *My call.*
- **Agents on both hosts run as systemd services, not containers.** `risdb` has no
  Docker; on `risweb` this lets the agent read systemd unit state (the GitHub runner)
  and keeps the Docker socket out of the hub. *My call.*
- **Hub runs in a compose project** `didban` on `risweb` with its own Loki, separate
  from `afraz-monitoring`, so removing the old stack later touches nothing. *My call.*
- **UI language English** for v1 (operator decision), with copy kept in one place
  so Persian can be added later.
- **Hub address** `https://192.168.51.33:8443/`, TLS with Didban's **own**
  self-signed certificate for IP `192.168.51.33`, generated by `didban keys init`
  and kept in the hub volume. It does not reuse Afraz's certificate files (two exist
  on the host, `/etc/ssl/ris-ui-ac-ir/` and `/etc/afraz/tls/`, and the latter's key is
  world-readable). The browser warns once; the operator trusts it. *My call; builder
  confirms the port is free.*
- **Database host state:** `hosts.md` (snapshot 2026-10-28) recorded no backups on
  `risdb`, while `deploy/db-backup/` and `servers.md` describe pgBackRest timers.
  Didban does not assume either: the agent discovers backup units by name pattern
  (§7.4). *My call.*
- **Log loss during a Didban outage is best effort.** On reconnect the hub resumes
  from Docker's retained logs; if its cursor is older than the oldest retained line,
  the UI marks the gap ("logs missing for worker-jcr, 02:10–03:40"). No extra
  buffering. During the trial the old Loki still holds a copy. *My call.*

## 7. Architecture

```
                    browser on the LAN
                           │ https://192.168.51.33:8443
┌──────────────────────── risweb ─────────────────────────────────────────┐
│  compose project "didban"                                               │
│   ┌──────────── hub (container) ─────────────┐      ┌──────────┐        │
│   │ UI + API + SSE · login · SQLite          │─────▶│   Loki   │        │
│   │ log assembler + error grouper            │ push │ (no port)│        │
│   │ checks scheduler · alert engine ─────────┼──▶ Telegram API          │
│   └───────────┬─────────────────────┬────────┘      └──────────┘        │
│               │ unix socket          │ mTLS over 10.0.200.41→.42        │
│   ┌───────────▼──────────┐           │                                  │
│   │ agent (systemd)      │           │                                  │
│   │ docker.sock · /proc  │           │                                  │
│   │ systemd units · exec │           │                                  │
│   │ allow-list (phase 2) │           │                                  │
│   └──────────────────────┘           │                                  │
└──────────────────────────────────────┼──────────────────────────────────┘
                                       ▼
┌──────────────────────── risdb ──────────────────────────────────────────┐
│   agent (systemd, built without exec support)                           │
│   /proc · systemd units (postgres, pgbackrest timers) · journald        │
│   PostgreSQL stats via unix socket, role with pg_monitor                │
└─────────────────────────────────────────────────────────────────────────┘
```

### 7.1 The hub dials the agents (pull)

Like Beszel today, the hub connects to each agent; agents never connect out. This
fits the `risdb` firewall (it already accepts only `10.0.200.41`) and needs no new
port published on `risweb`.

- `risweb` agent: listens on a unix socket (e.g. `/run/didban/agent.sock`, group
  `didban`), bind-mounted into the hub container.
- `risdb` agent: listens on `10.0.200.42:<port>` (proposed `45880`). **The operator
  adds one UFW rule on `risdb`** allowing that port from `10.0.200.41`.
- Hub–agent traffic is authenticated even on the private link: mutual TLS with
  certificates generated by `didban keys init` (hub CA, one cert per agent), pinned
  on both sides. The unix socket path uses file permissions plus the same client cert.

### 7.2 What an agent provides

Every agent exposes a small, versioned API to the hub:

- **Snapshot** (polled every 15 s): host CPU %, load 1/5/15, memory and swap, disk
  usage per mount, disk IO, network rx/tx, uptime.
- **Containers** (`risweb` only): per container: compose project/service, name,
  state, health, started-at, restart count, image tag, CPU %, memory, network. Read
  from the Docker API **without exposing `Config.Env` or `docker inspect` output**;
  the agent drops those fields before they leave the process.
- **Units:** state of a configured list of systemd units (active state, sub-state,
  last result, last trigger and next elapse for timers). `risweb`:
  `actions.runner.*`. `risdb`: `postgresql@16-main`, every `afraz-pgbackrest-*` and
  `afraz-backup-*` unit and timer.
- **Log streams:** `GET logs?stream=<id>&since=<cursor>` streams raw lines.
  Docker containers via the Docker logs API (with timestamps); journald units via
  journal cursors. **Cursors are owned by the hub** and stored in SQLite, so after a
  hub or agent restart the hub resumes from its last cursor: no loss, no duplicates,
  no buffering in the agent.
- **PostgreSQL** (`risdb` only): via the local socket as role `didban` (member of
  `pg_monitor`, no table access): up/version, connections by state vs
  `max_connections`, longest-running query and transaction (duration, state,
  database, application, first 200 characters of query text), `idle in transaction`
  count, waiting locks, database sizes, cache hit ratio, deadlocks, temp bytes.
- **Exec (risweb only, compiled allow-list):** see §7.5.

### 7.3 Log pipeline

1. Hub pulls lines from each stream (agent → hub).
2. **Event assembler** joins multi-line entries into one event per stream (§8).
3. Each event is written to Loki with labels `host`, `project`, `service`,
   `container`, `source` (`docker` | `journald`), `unit` (journald only), and
   structured metadata `level` and `fingerprint` (kept out of labels to keep stream
   count low).
4. Error-level events also update the **error group** in SQLite (§8.3).
5. Live tail in the UI is served from the hub's in-memory fan-out (SSE), not by
   polling Loki. History comes from Loki.

The browser never sends LogQL. The hub builds LogQL from typed filters
(host/project/service/level/text/regex/time range) with escaping, a maximum range
(proposed 7 days per query) and a maximum line count (proposed 5,000).

### 7.4 Checks

Fixed, compiled into the binary, configured by enabling/disabling and intervals:

| Check | How | Interval |
|---|---|---|
| Afraz HTTP | via the risweb agent: `GET https://ris.ui.ac.ir/health/` with the name resolved to `127.0.0.1` (as the operator's own `curl --resolve` check does), verified against system CAs; also records the certificate's days to expiry | 1 min |
| ScholarAtlas HTTP | `GET http://127.0.0.1:8001/health/` (via the risweb agent) | 1 min |
| Afraz async | exec in `afraz-prod/celery-beat`: `python manage.py async_status --check --ping` | 5 min |
| Afraz search | exec in `afraz-prod/web`: `python manage.py search_status` | 15 min |
| ScholarAtlas queues | RabbitMQ management API `127.0.0.1:15672` (read-only monitoring user), queue depth and consumers per queue | 1 min |
| Deploy runner | systemd `actions.runner.*` active | 1 min |
| Deployed revision | image tag of each app's `web` container (`afraz:<sha>`, `scholaratlas:<sha>`) | with snapshot |
| PostgreSQL | agent reachable and `SELECT 1` succeeds | 30 s |
| Backups | units matching `afraz-pgbackrest-*` / `afraz-backup-*` on `risdb`: last result and age of the last successful backup run. If **no such units exist**, the check reports "No backups configured" (shown red on Overview and Database, included in the daily heartbeat) | 5 min |

The exec checks give the agent `docker exec` power in phase 1. That is why the exec
list is compiled into the agent (container + fixed argv), checked by ID, and never
takes arguments from the hub or the user. Output is stored truncated (16 KB).

### 7.5 Phase 2: named actions

Same mechanism as exec checks: each action is `{id, label, host, project, service,
argv | compose-operation, confirm text}` compiled into the risweb agent. Examples:

- Restart `afraz-prod/web`; restart or force-recreate any ScholarAtlas worker.
- `afraz-prod/web`: `python manage.py search_reindex`.
- `afraz-prod/celery-worker`: `python manage.py sync_scholaratlas --source isi`
  (each variant a separate action; no free arguments).

Rules: POST with CSRF token, a confirm dialog naming exactly what will run, one run
at a time per action, streamed output, an audit row (who, when, action, exit code,
duration), and a Telegram notice "Restarted afraz-prod/web (by admin)". The `risdb`
agent is built without the exec package (Go build tag), so it cannot run commands
even if the hub is compromised.

## 8. Errors: assembling and grouping

This is the core UX win. Grafana showed every traceback line as its own entry.

### 8.1 Event start patterns (per source)

A new event starts on a line matching a known start pattern for that source; every
following line that does not match one is appended to the current event (cap 500
lines / 64 KB; flush after 2 s with no new line).

| Source | Start pattern (example) |
|---|---|
| Afraz Django (`web`, `celery-*`) | `2026-11-27 09:10:03,123 ERROR django.request Internal Server Error: /x/` |
| Gunicorn error log | `[2026-11-27 09:10:03 +0000] [42] [CRITICAL] WORKER TIMEOUT (pid:57)` |
| Gunicorn access log | one line per request; parsed for status ≥ 500 |
| Celery | `[2026-11-27 09:10:03,123: ERROR/ForkPoolWorker-1] Task x[id] raised unexpected: …` |
| nginx | access and error log lines (upstream 502/504) |
| journald | one entry per event (journald already keeps multi-line messages together) |
| ScholarAtlas | **confirm** after P1; until then gunicorn access ≥ 500 and Celery patterns |

Lines with no recognisable start pattern are single-line events with level unknown.

### 8.2 Levels

Parsed from the start line (`ERROR`, `CRITICAL`, `WARNING`, `INFO`, `DEBUG`; gunicorn
`[ERROR]`/`[CRITICAL]`; Celery `ERROR/…`). Access-log 5xx count as `ERROR`.

### 8.3 Fingerprint and groups

- **Python traceback:** exception class + innermost frame inside application code
  (paths under the app's source root, e.g. `/app/apps/…`, not `site-packages`),
  as `module:function`. Example: `KeyError @ apps.cartable.views:inbox`.
- **No traceback:** logger name + message with numbers, UUIDs, hex IDs, quoted
  strings and paths after the route normalised. Example:
  `django.request Internal Server Error: /fa/cartable/<n>/`.
- **Worker timeout:** a fixed group per project/service.

An **error group** row holds: fingerprint, title (exception + message, shortened),
project/service(s), first seen, last seen, count, 24 h sparkline, status
(`new`, `seen`, `resolved`, `ignored`), and a reference to the latest sample event
(stream + timestamp in Loki). A resolved group that recurs becomes `new` again
("regressed").

## 9. Screens

UX principles: plain words; no query language; relative times with exact time on
hover; every number says what it is and whether it is bad; every item clicks
through to detail; every view is a URL (Telegram links land on it); dark and light
themes; `/` focuses search; usable on a phone screen for alert links.

1. **Overview (home):** a row per app (Afraz, ScholarAtlas, Didban itself) with one
   dot per service; host cards for `risweb` and `risdb` (CPU, memory, disk, load,
   1 h sparkline); **open problems** (firing alerts) at the top when any exist;
   top error groups in the last 24 h; check results; deployed revision per app and
   runner status.
2. **App page:** services table: state, health, uptime, restarts, CPU, memory,
   revision. Errors and checks for that app.
3. **Service page:** live log tail, CPU/memory charts, restarts timeline, its error
   groups, its checks.
4. **Logs:** pick host → app → service(s) (or a systemd unit on either host); time
   presets (live, 15 m, 1 h, 6 h, 24 h, custom); text search with a "regex" toggle;
   level filter; multi-line events shown collapsed with "expand"; "show context"
   (±50 events around one); copy link; download the current result as text.
5. **Errors:** group list (count, first/last seen, services, sparkline, status);
   group detail: full traceback of the latest sample, other samples, request path,
   "open logs around this" link, mark seen/resolved/ignored.
6. **Hosts:** per host charts for 1 h / 24 h / 7 d / 30 d; per-container top lists.
7. **Database:** PostgreSQL panel (§7.2) and backups panel (last full/diff/verify/
   restore drill, age, result, next run).
8. **Alerts:** firing now, history, per-rule mute for 1 h / 1 day / until resolved.
9. **Settings:** Telegram target and "send test message"; check intervals; change
   password.
10. **Actions** (phase 2): the named actions grouped by app, with run history.

## 10. Alerts

Delivered to Telegram (Bot API `sendMessage`), with a configurable `https://` API
base (default `https://api.telegram.org`), an optional proxy URL, bot token and chat
ID (and optional thread ID).
The token is never logged or shown after it is saved.

Default rules (thresholds editable in Settings):

| Rule | Fires when |
|---|---|
| Service down | a container is not running or unhealthy for ≥ 1 min |
| Restart loop | ≥ 3 restarts in 10 min |
| New error | an error group is created or regresses |
| Error burst | an existing group logs ≥ 20 events in 5 min |
| Check failed | a check fails twice in a row |
| Disk | any mount ≥ 85 % used |
| Memory | available memory < 10 % for 5 min |
| Load | 5-min load > 1.5 × vCPU for 10 min |
| Agent lost | the hub cannot reach an agent for ≥ 2 min |
| PostgreSQL | down; connections ≥ 80 % of max; a transaction open ≥ 15 min |
| Backups | a backup unit failed; no successful backup in 26 h (only when backup units exist) |
| TLS certificate | the Afraz certificate expires in ≤ 21 days |

Behaviour: one message on firing and one on recovery; repeat a still-firing alert at
most every 2 h; group simultaneous alerts into one message; each message names what
broke in one line and links to the exact view. **Dead-man heartbeat:** a short daily
summary at 08:00 (like the backup heartbeat); if it does not arrive, Didban itself is
down.

During the trial, alerts go to a **separate chat or thread** so they don't duplicate
the existing Grafana alert and backup bot.

## 11. Security

- **Access:** LAN only. The hub publishes `192.168.51.33:8443` explicitly (never
  `0.0.0.0`), TLS only. Docker-published ports bypass UFW, so the bind address is
  the boundary.
- **Login:** one admin account created with `didban user set-password` (no default
  password). Password hashed with argon2id. Session cookie `HttpOnly`, `Secure`,
  `SameSite=Strict`, idle timeout 12 h. CSRF token on every POST. Login rate limit
  (5 failures per 15 min per IP). Security headers (CSP without inline scripts,
  `X-Frame-Options: DENY`).
- **Privilege split:** the hub container holds no Docker socket and no host mounts
  beyond its own data volume, the TLS cert (read-only) and the agent socket. Host
  power lives in the agents. The `risweb` agent runs as user `didban` in the
  `docker` group (root-equivalent, same trust level as Alloy and the Beszel agent
  today). The `risdb` agent runs as unprivileged user `didban` with read access to
  journald (`systemd-journal` group) and the `pg_monitor` role.
- **No secrets leave the agents:** container `Env`, `docker inspect` output, and
  mounted files are never collected. The `/srv/*` deploy roots (which hold
  `.env.production`) are never mounted or read.
- **Logs are sensitive** (they can contain user data); they are shown only behind
  login and never sent to Telegram (alerts carry titles, counts and links, not log
  bodies).
- **Input:** the browser never sends LogQL, SQL, shell or container commands. Filters
  are typed and allow-listed; regex search is RE2 (Go), length-limited.
- **Bounded work:** query range and line limits (§7.3), per-request timeouts, at most
  one run per exec check or action at a time.

## 12. Deployment

- Repository `didban` (new, independent of `arfaz-ui`).
- Build: Bun builds the UI → `go:embed` → static Go binary (`CGO_ENABLED=0`,
  linux/amd64). Hub image: minimal base with the binary. The host's link to GitHub
  is slow; a ~20–30 MB binary or image is acceptable. How the hub image is built
  and delivered (CI artifact vs. build on host like Afraz) is left to the builder.
- `risweb`: compose project `didban` with `hub` and `loki` (Loki unauthenticated and
  unpublished, reachable only on the compose network; config adapted from
  `afraz-monitoring`). The agent installed as `didban-agent.service`.
- `risdb`: binary copied through the jump host, `didban-agent.service`, a
  `didban` PostgreSQL role (`pg_monitor`, peer auth on the socket), one UFW rule
  for `10.0.200.41`.
- Coexistence: different ports, its own Loki and volumes; the old stack keeps running.
  Reading Docker logs twice (Alloy and Didban) is harmless.
- Note: Docker log files are Didban's resume source after an outage. Afraz sets no
  rotation (a daemon-level `50m × 5` limit is staged in
  `/etc/docker/daemon.json.pending`); ScholarAtlas keeps `10m × 3` per container.
  Changing either is out of scope (the operator's decision).

## 13. Prerequisites outside Didban

- **P1 (ScholarAtlas repo):** add a production `LOGGING` config that writes
  `django.request` errors with tracebacks to stderr (like Afraz's
  `{asctime} {levelname} {name} {message}` formatter). Without it, ScholarAtlas web
  errors appear only as 500s in the access log, without tracebacks.
- **P2 (risdb):** UFW rule for the agent port from `10.0.200.41`; `didban` PG role.
- **P3 (RabbitMQ):** a read-only `monitoring`-tagged user for the management API.

## 14. Milestones

Each milestone is usable on its own, alongside the old stack.

1. **M1 — risweb status, logs, errors.** Repo skeleton, hub + risweb agent, login,
   Overview/App/Service/Logs/Errors/Hosts (risweb), Loki pipeline, event assembler
   and grouping for Afraz. Deployed on risweb.
2. **M2 — Checks.** All §7.4 checks for risweb, revisions, runner status.
3. **M3 — risdb agent.** Host load, PostgreSQL panel, backups panel, journald logs
   for postgres and backup units.
4. **M4 — Telegram alerts.** Rules, mute, recovery, heartbeat, test message; trial
   chat.
5. **M5 — Named actions (phase 2).** Allow-list, confirm, audit, Telegram notice.

Migrating off Grafana/Loki-old/Alloy/Prometheus/Kuma/Beszel is a separate decision
after M4 has run for a while.

## 15. Left to the builder

- Go package layout, HTTP router (standard library `net/http` preferred), SSE
  implementation, SQLite schema and migrations, Loki client (plain HTTP push/query).
- Exact chart library for the UI (prefer one small dependency) and component
  styling approach (no large UI kit required).
- Agent API encoding (JSON over HTTP/2 is fine) and versioning.
- Test strategy: unit tests for the event assembler and fingerprinting against real
  log samples from both apps; integration tests against a local Docker and Loki.
- Hub image build and delivery path.

## 16. Open questions (for the operator)

All answered (2026-11-27):

- **Q1 Telegram reach:** directly or through a proxy. Settings therefore hold an
  optional proxy URL (`http://`, `https://` or `socks5://`, handled by Go's
  `net/http` transport, no extra dependency) besides the `https://` API base.
  "Send test message" reports which path was used and the error if it fails.
- **Q2 Name:** Didban.
- **Q3 UI language:** English only for v1.
