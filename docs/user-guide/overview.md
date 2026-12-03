# Overview

The home page answers "is anything wrong right now?" in a few seconds.

![The Didban overview: status banner, four summary tiles and the host card.](../assets/overview.png)

## The banner

The banner at the top says either **All systems operational** or *N issues
need attention*. Below it, a **Problems** list names each issue in one line:

- an app that has a service which is down
- a check that is failing, with its summary
- a host that is stale or unreachable

Start with these; each one links to the page that explains it.

## Summary tiles

| Tile | Counts |
|---|---|
| Apps healthy | apps with every service running, out of all configured apps |
| Services running | services in a running state, out of all services |
| Hosts reporting | hosts whose agent answered recently |
| Average CPU | mean CPU across reporting hosts |

## Apps

One row per app, with one dot per service. A dot's colour is the service's
state; hover for its name and state, or click it to open the service page.
Each row also shows the app's **checks** and its deployed **revision** (the
image tag of its `web` container, for example the commit SHA).

Apps are the Compose projects listed in the hub config under `apps`; the
label comes from there. See [Hub configuration](../reference/hub-config.md#apps).

## Hosts

One card per host with CPU, memory, disk and load, and a one-hour CPU
sparkline. A card says *last seen* when the host has stopped reporting, and
the sidebar shows an overall host status (*All hosts reporting*, or how many
are not).

Click a card to open the [host page](hosts.md).

## Top errors, last 24 h

The error groups that logged the most in the last day. Click one to open its
[detail](errors.md). If there are none, the page says so.

## Service states

| State | Meaning |
|---|---|
| Running | the container runs and, if it has a health check, is healthy |
| Starting | running, health check not yet passed |
| Unhealthy | running, health check failing |
| Restarting | Docker is restarting it |
| Degraded | some of the service's containers are not running |
| Stopped (state) | not running; the Docker state is shown |
| Unknown | the host is unreachable, so the state is not known |
