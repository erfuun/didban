# Logs

Search container logs and systemd unit logs, live or in the past, without a
query language.

## Choosing what to see

| Control | What it does |
|---|---|
| **Host** | The machine whose logs you want |
| **App** | A Compose project, or **All apps** |
| **Services** | One or more services of that app. On a host that reports units (such as `risdb`), the postgres and backup units are listed here too |
| **Levels** | Debug, Info, Warning, Error, Critical |
| **Search text** | Finds lines that contain the text |
| **Regex** | Reads the search text as a regular expression (Go's RE2 syntax, length limited) |
| **Time range** | **Live**, 15 min, 1 h, 6 h, 24 h, or a custom range |

Press `/` to jump to the search box.

## Live and past

- **Live** streams new lines as they arrive. If you scroll up, auto-scroll
  pauses and **Jump to latest** brings it back. If the connection drops, the
  page reconnects and warns that some lines may be missing.
- A **past range** is queried from Loki. By default the newest 500 lines are
  shown; the page says when more matched and asks you to narrow the filter.

## Multi-line events

A Python traceback, a Gunicorn worker timeout and a Celery failure are each
**one event**, not dozens of lines. Long events are collapsed: use **Show N
more lines** and **Show less**.

## Show context

**Show context** on an event loads the lines before and after it, so you can
see what led up to it.

## Sharing and exporting

- **Copy link** puts the current filter in your clipboard, and the link opens
  the same view.
- **Download** saves the current result as a text file.

## Limits

These keep one search from overloading the hub or Loki:

| Limit | Value |
|---|---|
| Longest time range per query | 7 days |
| Most lines per query | 5,000 (default 500) |
| Live views open at once | 8 |
| Log retention in Loki | 15 days with the shipped `deploy/loki.yaml` |

!!! tip "\"Logs are not available\""
    The hub caps how much of a Loki answer it reads. A very wide range with
    many long events (such as tracebacks) can exceed the cap. Retrying does
    not help: narrow the time range or add a filter.

!!! warning "Gaps"
    If Didban was not collecting from a host for a while (an outage or a
    restart), the page shows *"Didban was not collecting from host …; lines
    may be missing."* Docker keeps its own log files, and on reconnect the hub
    resumes from where it stopped, as long as Docker still holds those lines.

## Which formats are understood

Event boundaries and levels are parsed for Afraz-style Django logs, Gunicorn
(error and access, with HTTP 5xx access lines treated as errors), Celery, nginx and journald.
A line in an unknown format is a single event with an unknown level. See
[Errors](errors.md) for how errors are grouped.
