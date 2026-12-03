# Performance

Open **Performance** in the sidebar, or go to `/performance`. It answers "how
fast is it, and how bad does it get?" with percentiles instead of averages.

Pick a **time range**: 1 h, 24 h (the default), 7 d or 30 d. Percentiles need a
fair number of samples to mean anything, so a day is the starting point.

## Reading a percentile

Sort every measurement from fastest to slowest. The **p50** is the one in the
middle: the typical case. The **p95** is the level that 95 out of 100 were at
or under, and the **p99** the level that 99 out of 100 were at or under. The
tail is where users feel pain, and an average hides it: one request in a
hundred taking five seconds barely moves the average but is exactly the p99.

Didban uses the nearest-rank method, so every percentile is a value that was
really measured, never an interpolated one.

## Response time

One row per check that ran in the range:

| Column | Meaning |
|---|---|
| p50, p95, p99, Max | how long the check took to answer, in milliseconds or seconds |
| Availability | the share of runs that did not fail |
| Runs | how many times the check ran, and how many of those failed |

A check that does not measure a response time (such as the runner units
check) shows a dash for the times but still has availability. A failed run,
such as a refused connection, has no response time but counts against
availability. Availability is cut, not rounded: 99.996% reads 99.99%, so
"100%" always means no failure at all.

Under the table, one chart per check draws p50, p95 and p99 across the range.
A p99 line that jumps while p50 stays flat means a few slow requests, not a
slow service.

Check runs are kept for 30 days.

## Hosts

For each host, the p50, p95 and p99 of CPU and memory use, the p95 of the
1-minute load next to its number of vCPUs, and how many samples they cover.

For 1 h and 24 h the percentiles come from the raw samples (kept 48 hours). For
7 d and 30 d they come from the 5-minute averages, because that is all that is
kept for older data. A spike shorter than five minutes is averaged away
there, so those percentiles read lower than the real peaks; the page says so
when it applies.
