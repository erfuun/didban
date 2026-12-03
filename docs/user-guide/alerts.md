# Alerts

Didban tells you on Telegram when something breaks, and once a day that it is
still alive. The **Alerts** page shows what is firing, lets you mute rules,
and keeps the history.

!!! info "Nothing is sent until Telegram is set up"
    Alerts are always detected and shown here. If Telegram is not configured
    (or switched off) the page says so and links to Settings. Setup is
    described in [Telegram alerts](../operations/telegram.md).

## Firing now

Each firing alert has a title, a severity (**Critical** or **Warning**), how
long it has been firing, and whether it has been announced. You can mute it
for **1 hour**, **1 day** or **until resolved**.

## Rules

| Rule | Fires when (defaults) |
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

All thresholds are editable in [Settings](settings.md#alert-thresholds).
While an agent is lost, nothing else is reported for that host, because what
it last said is out of date.

You can mute a whole **rule** from the rules list. A muted rule silences
every alert it raises, until the time you chose.

## Muting

A muted alert still shows as firing, but sends nothing, not even its
recovery. A mute that lasts *until resolved* ends when the alert does.

## History

Every alert that has fired: the rule, when it fired and the outcome (**Still
firing** or *Resolved after …*).

## What a Telegram message contains

One message when an alert fires and one when it recovers, a reminder at most
every 2 hours while it still fires, and alerts that fire together share one
message. A message has a one-line title and a link to the exact view, and
never log text.

## Daily summary

At 08:00 (`heartbeat_at`, in the hub's `timezone`) a short message lists the
hosts and services reporting, firing alerts, the state of the backups and new
errors. **If it does not arrive, Didban itself is down.** After a restart,
the summary is still sent once for that day, up to two hours late.
