# Hosts

Open a host from its card on the [Overview](overview.md), or at
`/hosts/<host>`.

![The host page with CPU and load charts.](../assets/host.png)

## Charts

Pick a **time range**: 1 h, 24 h, 7 d or 30 d.

| Chart | Shows |
|---|---|
| CPU | percent busy |
| Load | 1-minute load, against the number of vCPUs |
| Memory | percent used |
| Highest disk usage | the fullest mount |

Short ranges use raw samples (kept 48 hours); longer ranges use 5-minute
rollups (kept 30 days). A range with no data says so.

## Top containers

Two lists: the **top containers by CPU** and **by memory**, with their
service names. Click one to open the service page.

## Units

On a host that reports systemd units (such as `risdb`), the **Units** panel
lists each unit's state, the result of its last run, when it finished and
when it runs next. A unit that ran before a reboot shows *Not run since
boot*, because systemd forgets the time of the last run after a reboot.

## Last error

The most recent error from this host, if any, with a link to its group.

!!! note "What is not charted"
    The agent collects disk usage but not disk I/O. It reports network byte
    counters, but the hub neither stores nor charts them.
