# Telegram alerts

Rules, messages and mutes are described in the [user guide](../user-guide/alerts.md). This page is the setup.

Didban tells you on Telegram when something breaks, and once a day that it is
still alive. Nothing is sent until you set it up, and nothing about it needs a
restart: it is all in **Settings** in the UI.

## Set up

1. **Create a bot.** In Telegram, talk to `@BotFather`, send `/newbot` and keep
    the token it gives you (it looks like `123456789:AAH...`).
2. **Choose where messages go.** Add the bot to a chat or group. During the
    trial, use a **separate chat or topic**, so alerts do not duplicate the
    ones you already get from Grafana and the backup bot. To find the chat ID,
    send the bot a message and open
    `https://api.telegram.org/bot<TOKEN>/getUpdates`: the `chat.id` is a number
    (negative for groups). For a topic in a group, the thread ID is the
    `message_thread_id` of a message sent in it.
3. **Set the links.** In `/etc/didban/hub/hub.json` set `public_url` to where
    you open the UI (`https://192.168.51.33:8443`) so every message links to the
    exact view. Without it messages carry no links, and the hub logs a warning.
    Optionally set `timezone` (an IANA name, default `UTC`) and `heartbeat_at`
    (`HH:MM`, default `08:00`) for the daily summary, then restart the hub.
4. **Fill in Settings → Telegram**: turn alerts on, paste the token, the chat
    ID and the thread ID if any, **Save**, then **Send test message**. The result
    says whether the message went direct or through a proxy, and why it failed
    if it did.

If risweb cannot reach `api.telegram.org`, put a proxy in the Proxy field
(`http://`, `https://` or `socks5://`). The API base can be changed too, for
example `https://tapi.bale.ai`. The hub container needs outbound HTTPS to
whichever it uses.

## What is sent

One message when an alert fires and one when it recovers, a
reminder at most every 2 hours while it still fires, and alerts that fire
together share one message. A message has a one-line title and a link, and
never log text.

| Rule | Fires when (defaults, all editable in Settings) |
|---|---|
| Service down | a container is not running, or unhealthy, for 1 min |
| Restart loop | 3 restarts in 10 min |
| New or returning error | an error group is created or comes back after being resolved |
| Error burst | one error group logs 20 events in 5 min |
| Check failed | a check fails twice in a row |
| Disk nearly full | a mount is at least 85 % used (clears below 80 %) |
| Low memory | under 10 % available for 5 min |
| High load | 5-minute load above 1.5 × vCPUs for 10 min |
| Agent lost | the hub cannot reach an agent for 2 min |
| PostgreSQL | down; connections at 80 % of the maximum; a transaction open 15 min |
| Backups | a backup unit failed; no successful backup in 26 h (only when backup units exist) |
| TLS certificate | the Afraz certificate expires within 21 days |

When an agent is lost, nothing else is reported for that host: what it last
said is out of date. Containers that are meant to exit, such as migration jobs,
would trip "service down"; list them as `project/service` under "Services the
service-down rule skips".

## Mutes

On the **Alerts** page, mute a rule for 1 hour or 1 day, or one
firing alert until it resolves. A muted alert still shows as firing, but sends
nothing, not even its recovery. A mute that lasts until the alert resolves ends
when the alert does.

## Daily summary

At 08:00 (`heartbeat_at`) a short message lists hosts and
services reporting, firing alerts, the state of the backups (including "No
backups configured") and new errors. If it does not arrive, Didban itself is
down. After a restart the summary is still sent once for that day, up to two
hours late.

## Things to know



- The bot token and any proxy password are stored in the hub's database on its
  data volume, in the clear. They are never shown again after saving and never
  appear in an API answer or a log, but anyone who can read the volume, or its
  backups, can read them. Revoke the token with `@BotFather` if the volume is
  ever exposed.
- Firing alerts and their recoveries survive a hub restart. The windows behind
  "restart loop" and "error burst" and the queue of new-error notices do not,
  so after a restart those two rules start counting from zero.
- A new error group is only announced if the error is under 10 minutes old, so
  a backfill or a replay after an outage does not flood the chat. It still
  appears on the Errors page.
- If Telegram is unreachable the hub retries with a growing pause (1 to 10
  minutes) and sends everything that is due in one message once it works.
