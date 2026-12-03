# HTTP API

!!! warning "Internal API"
    These endpoints exist to serve the Didban UI. They are not a stable public
    API and can change between releases. They are documented so you can script
    around Didban, and so you can see exactly what the browser can ask for.

## The hub

The hub serves the UI at `/` and the JSON API under `/api/`, over TLS only,
behind security headers (a CSP without inline scripts, `X-Frame-Options:
DENY`, `X-Content-Type-Options: nosniff`). An unknown `/api/` path is a JSON
`404`, never the UI page.

### Authentication

1. `POST /api/login` with `{"username": "admin", "password": "..."}`
   (`Content-Type: application/json`). On success the hub sets the cookie
   `didban_session` (`HttpOnly`, `Secure`, `SameSite=Strict`) and returns the
   username and a **CSRF token**.
2. Send the cookie with every call. For any method other than `GET` or
   `HEAD`, also send the token as the `X-CSRF-Token` header.
3. A session ends after 12 hours without use, on `POST /api/logout`, or when
   the password changes.

### Errors

Errors are JSON, `{"error": "<code>"}`, sometimes with `detail` or
`message`.

| Status | `error` | Meaning |
|---|---|---|
| 400 | `invalid_query`, `invalid`, `invalid_range` | a rejected filter or setting; `detail`/`message` says which |
| 401 | `unauthenticated`, `invalid_credentials` | no session, or a wrong login |
| 403 | `csrf` | missing or wrong `X-CSRF-Token` |
| 404 | `not_found` | unknown path or item |
| 405 | `method_not_allowed` | with an `Allow` header |
| 409 | `busy` | that action is already running |
| 415 | `unsupported_media_type` | a body must be `application/json` |
| 429 | `rate_limited` | too many failed logins; `Retry-After` says how many seconds |
| 502 | `agent_unavailable` | the agent could not be reached |
| 500 | `internal` | a hub failure, logged on the hub |

### Endpoints

| Method and path | Purpose |
|---|---|
| `GET /api/health` | liveness; no login needed; `{"status":"ok"}` |
| `POST /api/login` | start a session |
| `POST /api/logout` | end it |
| `GET /api/me` | the signed-in user and CSRF token |
| `GET /api/overview` | apps, hosts, checks, top errors and problems |
| `GET /api/apps/{project}` | one app: services, checks, errors |
| `GET /api/apps/{project}/{service}` | one service |
| `GET /api/hosts/{host}?range=1h\|24h\|7d\|30d` | one host with chart series |
| `GET /api/performance?range=1h\|24h\|7d\|30d` | percentiles (p50, p90, p95, p99) of check response times, availability, and host CPU, memory and load; default `24h` |
| `GET /api/database` | PostgreSQL statistics and backups |
| `GET /api/logs` | past logs; see below |
| `GET /api/logs/context` | lines around one event (`host`, `container`, `time`) |
| `GET /api/live/logs` | live log tail as server-sent events (at most 8 at once) |
| `GET /api/errors` | error groups; filter with repeated `status` and with `project` |
| `GET /api/errors/{id}` | one error group |
| `POST /api/errors/{id}/status` | body `{"status": "new\|seen\|resolved\|ignored"}` |
| `GET /api/alerts` | firing alerts, rules and history |
| `POST /api/alerts/mute` | body `{"kind", "target", "duration"}`; duration is `1h`, `1d` or `resolved` |
| `POST /api/alerts/unmute` | remove a mute |
| `GET /api/actions` | actions each host offers, and recent runs |
| `GET /api/actions/runs/{id}` | one run with its output |
| `POST /api/actions/{host}/{id}/run` | start an action; `202` with the run |
| `GET /api/settings` | Telegram settings (the token is never returned), thresholds |
| `PUT /api/settings/telegram` | save Telegram settings |
| `POST /api/settings/telegram/test` | send a test message |
| `PUT /api/settings/thresholds` | save alert thresholds |
| `POST /api/settings/password` | change the password |

### Log queries

`GET /api/logs` takes only typed filters. The browser never sends LogQL: the
hub builds the query itself, with escaping.

| Parameter | Meaning |
|---|---|
| `host`, `project` | exact names |
| `service` | repeat for several services |
| `level` | repeat: `debug`, `info`, `warning`, `error`, `critical` |
| `q` | text to find |
| `regex` | `1` to read `q` as an RE2 regular expression, `0` otherwise |
| `from`, `to` | RFC 3339 times. `to` defaults to now and `from` to one hour before `to` |
| `limit` | 1 to 5,000; default 500 |

The range may be at most 7 days. Each request has a 30-second deadline.

## The agent

The agent serves a small versioned API to the hub over **mutual TLS**, on a
unix socket or TCP address (`listen`). Only the hub's certificate, signed by
the same CA, is accepted.

| Method and path | Purpose |
|---|---|
| `GET /v1/info` | name, version and capabilities |
| `GET /v1/snapshot` | host CPU, load, memory, disk, network, uptime and containers |
| `GET /v1/streams` | the log streams available |
| `GET /v1/logs?stream=<id>&since=<cursor>` | raw log lines after a cursor |
| `GET /v1/checks` | the latest check results |
| `GET /v1/units` | the states of the configured systemd units |
| `GET /v1/postgres` | PostgreSQL statistics |
| `GET /v1/actions`, `GET /v1/actions/runs/{run}` | the action list and a run (only with `actions` on) |
| `POST /v1/actions/run/{id}` | start an action (only with `actions` on) |

Only `GET` is accepted except for starting an action. Cursors are owned by
the hub and stored in its database, so a restart of either side resumes
without loss or duplicates.
