# Apps and services

## App page

Click an app on the Overview (or open `/apps/<project>`) to see:

- **Services**: a table with state, uptime, restarts, CPU, memory and
  **revision** for every service of the app.
- **Checks**: results of the background checks that belong to the app, with
  status, result and the time of the last update. A result that has not been
  refreshed for three intervals shows as a warning ("no recent result").
- **Errors**: the error groups that belong to this app.

## Service page

Click a service (or open `/apps/<project>/<service>`) to see:

- its **status, uptime, restarts, revision** and the host it runs on
- **CPU** and **memory** charts for the last hour
- its **error groups** and **checks**
- a **live log tail** with a link to open the same view in [Logs](logs.md)

!!! note "Restarts"
    The page shows the restart count but not a timeline of restarts yet. The
    [Alerts](alerts.md) page records when a restart loop fired.

## Where the data comes from

The agent reads containers from the Docker API and reports only what the UI
needs: name, Compose project and service, state, health, start time, restart
count, image tag, CPU, memory and network counters. It never reports a
container's environment variables or `docker inspect` output.
