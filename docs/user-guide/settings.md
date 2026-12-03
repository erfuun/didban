# Settings

## Telegram

| Field | Notes |
|---|---|
| **Send alerts to Telegram** | master switch |
| **API base** | `https://api.telegram.org`, or a compatible service such as `https://tapi.bale.ai` |
| **Proxy** | optional `http://`, `https://` or `socks5://`, for when the hub cannot reach Telegram directly |
| **Bot token** | from `@BotFather`. Stored on the hub and never shown again |
| **Chat ID** | a number such as `-1001234567890`, or `@channelname` |
| **Thread ID** | optional topic inside a group; `0` for none |

Choose **Save**, then **Send test message**. The test uses the saved
settings, and its result says whether the message went direct or through the
proxy, and why it failed if it did.

To keep a saved token or a proxy password, leave its field empty. Use **Remove
the token** or **Remove the proxy** to delete them.

If the hub config has no `public_url`, the page warns that messages carry no
links. See [Telegram alerts](../operations/telegram.md) for the full setup.

## Alert thresholds

Each number behind an [alert rule](alerts.md#rules) can be changed. The
defaults are the recommended values; **Reset to defaults** restores them.

| Setting | Default | Allowed |
|---|---|---|
| Service down for (minutes) | 1 | 0–1440 |
| Restart loop: restarts | 3 | 2–1000 |
| Restart loop: window (minutes) | 10 | 1–1440 |
| Error burst: events | 20 | 2–100000 |
| Error burst: window (minutes) | 5 | 1–60 |
| Check failed after (failed runs in a row) | 2 | 1–20 |
| Disk nearly full at (% used) | 85 | 50–99 |
| Low memory below (% available) | 10 | 1–50 |
| Low memory: must last (minutes) | 5 | 0–1440 |
| High load above (× vCPUs) | 1.5 | |
| High load: must last (minutes) | 10 | 0–1440 |
| Agent lost after (minutes) | 2 | 1–1440 |
| PostgreSQL connections at (% of maximum) | 80 | 10–100 |
| PostgreSQL transaction open for (minutes) | 15 | 1–10080 |
| No backup for (hours) | 26 | 1–720 |
| Certificate expires within (days) | 21 | 1–365 |
| Repeat a still-firing alert every (hours) | 2 | 1–168 |

**Services the service-down rule skips**: one `project/service` per line, for
containers that are meant to exit, such as migration jobs. They would trip
the *service down* rule otherwise.

!!! info "Not editable here"
    How often each check runs is not a setting. The intervals are compiled
    into the agent, because the agent schedules its own checks. See
    [Checks](../operations/checks.md).

## Account

**Change password** asks for the current password and a new one of at least
12 characters that differs from the old one. You are signed out everywhere,
this tab included, and sign in again with the new password.

If you forget the password, reset it from the host with
[`didban user set-password`](../reference/cli.md#didban-user-set-password).
