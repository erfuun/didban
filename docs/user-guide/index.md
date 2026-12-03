# User guide

A tour of every page in the Didban UI. Open the hub in a browser
(`https://<hub-address>:8443/`) and sign in as **admin**.

| Page | Use it to | Guide |
|---|---|---|
| Overview | See at a glance whether anything is wrong | [Overview](overview.md) |
| App and service pages | Look at one app or one service | [Apps and services](apps-services.md) |
| Logs | Read and search container and unit logs, live or past | [Logs](logs.md) |
| Errors | Triage errors grouped by cause | [Errors](errors.md) |
| Host | Check CPU, load, memory and disk of a host | [Hosts](hosts.md) |
| Performance | See p50, p95 and p99 response times and host load | [Performance](performance.md) |
| Database | Look at PostgreSQL and backups | [Database](database.md) |
| Alerts | See what is firing, mute noisy rules | [Alerts](alerts.md) |
| Actions | Run a named maintenance action | [Actions](actions.md) |
| Settings | Set up Telegram, tune thresholds, change the password | [Settings](settings.md) |

## Things that work everywhere

- **Every view is a link.** Filters live in the URL, so you can paste a link
  to a Logs search or an error into chat, and Telegram messages link to the
  exact view.
- **Relative times, exact on hover.** "5 min ago" is shown; hover to see the
  full time.
- **Dark and light themes.** The switch is in the sidebar.
- **The page keeps itself fresh.** The UI polls the hub. If a refresh fails,
  it keeps showing the last data and says so.
- **Pages appear when they have something to show.** The **Database** page
  appears once a database host reports, and **Actions** once an agent offers
  actions.

!!! info "Language"
    The UI is English only for now. All of its text is kept in one file
    (`web/src/copy.ts`), so another language can be added later.

## Signing in and out

There is one account, `admin`. Its password is set with
[`didban user set-password`](../reference/cli.md#didban-user-set-password).
After 5 failed sign-ins from one address within 15 minutes, further attempts
are refused for a while and the page says how long to wait. A session ends
after 12 hours without use, or when you choose **Sign out**.
