# Build tags

Go build tags remove capabilities from the binary itself, so they cannot be
turned on by configuration, or by a compromised hub.

| Tag | Removes | Effect on config |
|---|---|---|
| `noexec` | running commands in containers: the exec checks and named actions | the agent **refuses to start** with `checks.exec` or `actions` on |
| `nojournal` | running `journalctl` | the agent refuses to start with `journal` on, which also removes the postgres and backup unit logs |

A binary built with neither tag has both capabilities, which are still off
until the agent config switches them on.

## Building

The Dockerfile takes build arguments:

| Argument | Default | Meaning |
|---|---|---|
| `VERSION` | `dev` | stamped into the binary; shown by `didban version` |
| `TAGS` | empty | space-separated Go build tags |

```sh
docker build -t didban:local --build-arg VERSION=0.1.0 .                       # risweb
docker build -t didban:risdb --build-arg TAGS=noexec .                         # risdb: no command execution
docker build -t didban:strict --build-arg TAGS="noexec nojournal" .            # neither
```

The image builds the UI with Bun, embeds it into the binary, and compiles a
static Go binary (`CGO_ENABLED=0`) into a distroless, non-root image.

## Which tags where

| Host | Tags | Why |
|---|---|---|
| `risweb` | none | needs Docker exec for the checks, and optionally actions |
| `risdb` | `noexec` | needs `journalctl` for postgres and backup logs, never needs to run commands |
| a host where logs from units are not wanted either | `noexec nojournal` | smallest agent |

CI also builds with `-tags noexec` on every push, so that configuration cannot
break unnoticed.
