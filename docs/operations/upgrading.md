# Upgrade and roll back

## Upgrade

Each tagged release publishes `didban_<version>_linux_{amd64,arm64}.tar.gz`
with `SHA256SUMS`, and the image `ghcr.io/erfuun/didban:<version>`. Read the
[changelog](../changelog.md) first.

The hub applies its database migrations itself when it starts, so an upgrade
is "replace the binary, replace the image, restart".

1. **Back up the hub data volume** (see below).
2. **Replace the binary** the agent runs, then restart the agent:

    ```sh
    sudo install -m 0755 /tmp/didban /usr/local/bin/didban
    sudo systemctl restart didban-agent
    ```

    Get the new binary by building the image as in
    [install step 2](install.md), or from the release tarball (check it
    against `SHA256SUMS`).

3. **Replace the hub image.** Set the new tag in `DIDBAN_IMAGE` in
   `/etc/didban/compose.env` (or rebuild `didban:local`), then:

    ```sh
    sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml up -d
    ```

4. **Repeat on `db`** if you added it, using the binary built with
   `TAGS=noexec` (see [Add a database host](add-db.md)).
5. **Smoke test.** Open the UI, check that every host is reporting, and run
   `sudo systemctl restart didban-agent`: within 30 seconds the Overview shows
   the host reachable again, without restarting the hub.

!!! note "What a restart forgets"
    The windows behind the *restart loop* and *error burst* rules, and
    notices of new errors that were not yet sent, are kept in memory, so they
    count from zero after a restart. Firing alerts and recoveries are stored
    and survive. An agent forgets finished action runs, so a run in progress
    ends as *Lost*.

## Back up the data

The hub keeps its state in one SQLite database in the `/data` volume: the
admin account, error groups, alert state, check results, metrics and the
audit of action runs. Logs are in Loki's own volume.

!!! warning "The Telegram token is in the backup"
    The bot token and any proxy password are stored in that database in the
    clear. Treat backups of the volume as secrets. Revoke the token with
    `@BotFather` if a backup or the volume is ever exposed.

## Roll back and uninstall

```sh
sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml down   # add -v to also delete the data and Loki volumes
sudo systemctl disable --now didban-agent
```

Nothing else changed on the host except `/etc/didban`, `/run/didban`,
`/etc/tmpfiles.d/didban.conf`, the unit file and the binary; remove them to
fully uninstall. The old monitoring stack was never touched.

To go back to an earlier version instead of removing Didban, put the earlier
binary and image tag back and restart as above. Migrations are one-way, so
restore the data-volume backup from before the upgrade if the older hub
refuses to start.
