# Command line

`didban` is one binary. Run it with no arguments to list the commands.

```text
usage: didban <command> [args]
commands: agent  hub  keys  user  version
```

Exit status: `0` success, `1` runtime failure, `2` bad usage.

## `didban hub`

```sh
didban hub -config PATH [-web-dir DIR]
```

| Flag | Meaning |
|---|---|
| `-config` | path to the [hub config](hub-config.md) (required) |
| `-web-dir` | serve the UI from this directory instead of the embedded build; for UI development |

Stops cleanly on `SIGTERM` or `SIGINT`: it stops the server, then the
collectors, flushes pending logs to Loki, and closes the database.

## `didban agent`

```sh
didban agent -config PATH
```

| Flag | Meaning |
|---|---|
| `-config` | path to the [agent config](agent-config.md) (required) |

## `didban keys init`

Creates the private CA and the certificates for one hub and its agents.

```sh
didban keys init -out DIR -hub-ip IP -agent NAME[=IP] [-agent NAME[=IP] ...]
```

| Flag | Meaning |
|---|---|
| `-out` | output directory for certificates and keys |
| `-hub-ip` | IP address the hub's web certificate is valid for |
| `-agent` | an agent, as `NAME` or `NAME=IP` (repeat for each). Give an IP for an agent reached over TCP |

Writes the CA, the hub's web and client certificates, and one certificate
per agent. **The CA key never leaves the directory** you keep it in
(`/etc/didban/pki`, root only).

## `didban keys add-agent`

Issues one more agent certificate from an existing CA, so a host can be added
without replacing any certificate. It refuses to overwrite existing files.

```sh
didban keys add-agent -dir DIR -agent NAME[=IP]
```

| Flag | Meaning |
|---|---|
| `-dir` | directory holding `ca.crt` and `ca.key`, written by `keys init` |
| `-agent` | the new agent, as `NAME` or `NAME=IP` |

## `didban user set-password`

Sets the single admin account's password (at least 12 characters). It
prompts twice on a terminal, or reads one line from standard input.

```sh
didban user set-password -data DIR
```

| Flag | Meaning |
|---|---|
| `-data` | the hub's data directory (`/data` in the container) |

In production, run it inside the hub container:

```sh
sudo docker compose --env-file /etc/didban/compose.env -f deploy/compose.yml exec -it hub /didban user set-password -data /data
```

Use `exec -T` instead of `-it` to pipe the password in. Setting a password
again replaces it.

## `didban version`

Prints the version, which a release build sets with
`-ldflags "-X main.version=..."` (`dev` otherwise).
