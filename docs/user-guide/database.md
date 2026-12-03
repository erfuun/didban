# Database

The **Database** page appears in the sidebar once a database host (such as
`risdb`) reports PostgreSQL statistics. See
[Add risdb](../operations/add-risdb.md) to set that up.

## PostgreSQL

| Panel | Shows |
|---|---|
| Status | Up or Down, and the server version |
| **Connections** | in use out of `max_connections`, and **by state** |
| **Idle in transaction** | sessions waiting inside an open transaction |
| **Waiting locks** | sessions blocked by a lock |
| **Longest running query** | seconds, database, application, and the first 200 characters of the query |
| **Longest open transaction** | same fields |
| **Databases** | size, cache hit ratio, deadlocks, temporary files |

If the statistics are out of date, the page says *"Statistics are out of
date."*, and if the host does not report, *"This host is not reporting."*

!!! info "Query text"
    The first 200 characters of the longest query are shown. The role Didban
    uses has `pg_monitor` and nothing else, so it cannot read table data.

## Backups

For each backup unit (`afraz-pgbackrest-*`, `afraz-backup-*` or whatever you
list in `units`): its status (**Succeeded**, **Running now**, *Failed (result,
exit code)* or *No run since boot*), when it last finished and when it runs
next.

The **backups check** fails when no backup unit exists (*"No backups
configured"*), when a run failed, or when the newest success is older than 26
hours. After a reboot, the age is unknown until the next run and the check
only warns. See [Checks](../operations/checks.md) and
[Add risdb](../operations/add-risdb.md#backups).

Didban shows the state of backups. It does not replace the alerts your backup
scripts already send.
