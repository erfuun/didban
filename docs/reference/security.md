# Security model

Didban is designed so that a compromised page, or a compromised hub, gives as
little as possible on the hosts.

## Network

- **LAN only.** The compose file publishes the hub on one explicit address
  (`192.168.51.33:8443`), never `0.0.0.0`, and a test (`internal/deploycheck`)
  fails the build if a `ports:` entry in the deploy files binds anything else.
  Docker-published ports bypass UFW, so the bind address is the boundary.
- **TLS only.** The hub's web certificate is signed by Didban's own CA.
- **The hub dials the agents.** Agents never connect out, so a database host
  can keep a firewall that accepts only the hub.
- **Mutual TLS** between hub and agents, with certificates from
  `didban keys init`, even on the private link and the unix socket.
- **Loki publishes no port.** Only the hub reaches it.

## Sign-in

| Control | Value |
|---|---|
| Accounts | one admin, no default password: it is set with `didban user set-password` |
| Password storage | argon2id |
| Minimum length | 12 characters |
| Session cookie | `HttpOnly`, `Secure`, `SameSite=Strict` |
| Idle timeout | 12 hours |
| CSRF | a token on every request that is not `GET` or `HEAD` |
| Login rate limit | 5 failures per 15 minutes per address |

## Privilege split

- The **hub** container holds no Docker socket and no host mounts beyond its
  data volume, its certificates and the agent socket.
- The **risweb agent** runs as the `didban` user, in the `docker` group. That
  group is root-equivalent through the Docker socket (the same trust level as
  an existing log shipper), and Didban does not change that. What Didban
  limits is what the *agent program* will do when asked.
- The **risdb agent** runs as an unprivileged user with read access to
  journald and the `pg_monitor` PostgreSQL role, and is built without command
  execution.

## What is never collected

- Container environment variables and `docker inspect` output are dropped
  inside the agent before anything leaves the process.
- The deploy roots that hold secrets files are never mounted or read.
- Logs are shown only behind sign-in. They are **never** sent to Telegram:
  messages carry titles, counts and links.

## What the browser can ask for

The browser never sends LogQL, SQL, shell or container commands. Log filters
are typed and checked, regex search is RE2 and length limited, and work is
bounded: query range and line limits, per-request timeouts, and at most one
run per check or action at a time.

## Command execution

Two features run commands, and both are **compiled in as fixed lists**: no
argument comes from the hub, the UI or the network.

| Feature | Config | Notes |
|---|---|---|
| Exec checks | `checks.exec` | two fixed commands in two named containers; output cut at 16 KB |
| Named actions | `actions` | a fixed action list; each variant is its own action; output cut at 64 KB; every run audited |

To rule command execution out of a binary entirely, build with the `noexec`
tag. See [Build tags](build-tags.md).

## Secrets Didban holds

| Secret | Where | Note |
|---|---|---|
| CA private key | `/etc/didban/pki`, root only | never leaves that directory |
| Hub and agent keys | `/etc/didban/...`, mode 0600 | each readable only by the process that needs it |
| Admin password | hub database | hashed |
| Telegram bot token, proxy password | hub database | **in the clear**; never shown again or logged. Anyone who can read the volume or its backups can read them. Revoke the token with `@BotFather` if exposed |
| RabbitMQ password | a file, `password_file` | not in `agent.json` |

!!! danger "Never commit keys"
    Do not commit keys, certificates or `deploy/dev/keys/`. The directory is
    gitignored.
