# Actions

Named actions are the only way Didban can change something on a host. They
are **off by default**. If no agent offers actions, the page says so. How to
turn them on, and what they can do, is in
[Named actions](../operations/actions.md).

## Running an action

1. Open **Actions** and find the action (they are grouped by app and host).
2. Choose **Run…**. A confirmation names exactly what will run and where.
   **Focus starts on Cancel.**
3. Choose **Run it**. The output streams in while it goes.

A run ends as **Done**, **Failed** or **Lost**.

| State | Meaning |
|---|---|
| Done | exit code 0 |
| Failed | a non-zero exit code or an error |
| Lost | the hub lost contact with the agent while it ran, so the result is unknown. Check the service |

An action runs at most once at a time. Starting a running action again says
*"That action is already running."*

## The record

Every run is stored: who started it (`admin`), when, which action, its exit
code, any error, its output and how long it took. **Recent runs** lists the
newest; the hub keeps the newest 500 finished runs.

When a run ends, the hub sends one Telegram message, such as *"Restarted
afraz-prod/web (by admin) in 3s"*, with a link to the run. The message never
contains the output.

## Limits

- Output is cut at 64 KB.
- A command that outlives its 30-minute limit is abandoned, not killed
  (Docker cannot signal an exec).
- The agent forgets finished runs after its own restart. A run that was going
  then ends as Lost.
