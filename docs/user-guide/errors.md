# Errors

Grafana showed every traceback line as its own entry. Didban joins the lines
of one error into one event and groups events that share a cause.

## The list

Each row is an **error group**: a title, the services it affects, how many
times it happened in 24 hours and in total, when it was last seen, and a
sparkline of occurrences per hour.

Filter the list by status:

| Status | Meaning |
|---|---|
| **New** | created, or came back after being resolved |
| **Seen** | you have looked at it |
| **Resolved** | you consider it fixed |
| **Ignored** | known and not interesting |

A **resolved** group that happens again becomes **New** again, so a
regression is never hidden.

## How errors are grouped

The group's *fingerprint* is:

- **A Python traceback:** the exception class plus the innermost frame inside
  your application code (not `site-packages`), as `module:function`. For
  example, `KeyError: 'org_unit' (apps.cartable.selectors:scope_for)`.
- **No traceback:** the logger name and the message, with numbers, UUIDs, hex
  ids, quoted strings and paths normalised, such as
  `django.request Internal Server Error: /fa/cartable/<n>/`.
- **An HTTP 5xx access-log line:** grouped by project, status, method and the normalised path. A plain `500` is only grouped for projects listed in
  [`group_access_500`](../reference/hub-config.md#keys), because other apps log their own traceback for it.
- **A Gunicorn worker timeout:** one fixed group per project.

The application source roots are set by `app_roots` in the
[hub config](../reference/hub-config.md#app_roots) (default `/app/`).

## Group detail

The detail page shows:

- first seen, last seen, occurrence count and the current status
- the **latest occurrence**: time, host and container, with the traceback
  laid out so *your code* frames stand out and library frames can be
  collapsed
- **Open logs around this**, which opens [Logs](logs.md) at that moment
- buttons to **Mark seen**, **Resolve**, **Ignore** or **Reopen**

!!! note "Not yet"
    The detail shows the latest sample only. Other samples and the request
    path are not shown yet. If the sample's log line has aged out of Loki,
    the page says so.

## Alerts about errors

Two [alert rules](alerts.md#rules) watch errors: **New or returning error**
and **Error burst**. A new group is only announced if the error is under 10
minutes old, so a replay after an outage does not flood the chat.
