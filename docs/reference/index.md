# Reference

Exact facts, for looking things up. For how-to steps, use the
[user guide](../user-guide/index.md) or [operations](../operations/index.md).

| Page | What it lists |
|---|---|
| [Hub configuration](hub-config.md) | every key of `hub.json`, with defaults and validation |
| [Agent configuration](agent-config.md) | every key of `agent.json`, with the rules between keys |
| [Command line](cli.md) | `didban hub`, `agent`, `keys`, `user`, `version` |
| [HTTP API](http-api.md) | the hub's UI API and the agent's API |
| [Security model](security.md) | what is trusted, what is protected, what is never collected |
| [Build tags](build-tags.md) | `noexec` and `nojournal`, and the Docker build arguments |

Both config files are **JSON**, read strictly: an unknown key, or data after
the top-level object, is an error, and the process refuses to start with a
message naming the problem.
