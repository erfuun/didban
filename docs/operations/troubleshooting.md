# Troubleshooting

Start with the logs of the part that misbehaves:

```sh
sudo journalctl -u didban-agent -e                                   # the agent
sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml logs hub   # the hub
```

## The hub

| Symptom | Likely cause and fix |
|---|---|
| Browser warns about the certificate | Expected: it is signed by Didban's private CA (`/etc/didban/pki/ca.crt`). Trust that CA, or accept the warning once |
| Container fails to start with "forbidden by its access permissions" (Windows dev) | Windows reserves the port. Set `DIDBAN_DEV_PORT=18443` in `deploy/dev/.env` |
| Hub exits at start naming a config key | The config is validated strictly: unknown keys are errors. See [Hub configuration](../reference/hub-config.md) |
| Cannot sign in, "Too many sign-in attempts" | 5 failures per 15 minutes per address. Wait, then use the right password |
| Forgot the password | Run `didban user set-password -data /data` in the hub container |
| 403 `csrf` after the session changed | Reload the page |
| Telegram links are missing from messages | `public_url` is not set in `hub.json` |

## Agents and hosts

| Symptom | Likely cause and fix |
|---|---|
| A host shows *Unreachable* or the *Agent lost* alert fires | Check `systemctl status didban-agent` on that host; on risdb also check the firewall rule for port 45880 and that the hub's address entry in `hub.json` is right |
| The hub cannot read the agent socket | The container needs the `didban` group id: check `DIDBAN_AGENT_GID` in `/etc/didban/compose.env`, and that `/run/didban` exists with mode 0750 (it is made by tmpfiles, not `RuntimeDirectory=`) |
| TLS handshake errors between hub and agent | Certificates come from one CA. Re-check names and file modes in [install step 3](install.md); add an agent with `didban keys add-agent` rather than replacing certificates |
| Agent refuses to start with `checks.exec` or `actions` | It was built with the `noexec` tag. See [Build tags](../reference/build-tags.md) |
| Agent refuses to start with `journal` | It was built with `nojournal`, or `units` is empty |
| A backup unit is missing on the Database page | `units` lists only patterns; only units systemd currently has loaded appear. See [Add risdb](add-risdb.md#units) |

## Logs and errors

| Symptom | Likely cause and fix |
|---|---|
| "Logs are not available" | The Loki answer was too large or Loki is down. Narrow the range or add a filter; check the `loki` container |
| Lines missing after an outage | Expected. The page shows the gap; the hub resumes from Docker's retained logs |
| ScholarAtlas web errors have no tracebacks | ScholarAtlas production sets no `LOGGING`, so Django does not write request tracebacks to stderr. Add a production `LOGGING` config in that repository (design spec prerequisite P1) |
| A very long line arrives in pieces | Docker splits messages over 16 KiB. The agent does not rejoin them |
| Errors group oddly, or tracebacks are not recognised | The parsers are tested against fixtures derived from the documented formats, not production. Compare with `testdata/logs/` and see [Development](../development.md) |

## Checks and alerts

| Symptom | Likely cause and fix |
|---|---|
| A check says *no recent result* | It has not refreshed for three intervals: the agent may be stuck or the check disabled in `agent.json` |
| `scholaratlas-queues` fails | Test the RabbitMQ account with the `curl` in [Checks](checks.md#rabbitmq-user) |
| Alerts show, but nothing arrives in Telegram | Settings → Telegram: alerts on? token, chat id, thread id? Use **Send test message**; if the hub cannot reach Telegram, set a proxy |
| Alerts are noisy | Mute the rule, or raise its threshold in [Settings](../user-guide/settings.md#alert-thresholds). List run-to-completion containers under "Services the service-down rule skips" |
| No daily summary | Didban itself may be down. Check the hub container; the summary is sent up to two hours late after a restart |
