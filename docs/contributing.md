# Contributing and releasing

Setup, tests and the dev stack are in [Development](development.md). Before
opening a PR, run the Go and web checks listed there; CI runs the same.

## Rules

- Keep `gofmt -l .` empty and `go vet ./...` clean.
- Add or update tests with behaviour changes.
- Add a line under `## [Unreleased]` in `CHANGELOG.md`.
- Never commit keys, certificates or `deploy/dev/keys/`.
- If you change behaviour a person can see or configure, update the pages
  under `docs/` in the same PR (see below).

## Writing the docs

The documentation is Markdown in `docs/`, built with
[MkDocs](https://www.mkdocs.org/) and the
[Material](https://squidfunk.github.io/mkdocs-material/) theme, and published
with the landing page to GitHub Pages: the landing page at the site root, the
docs under `/docs/`.

| Section | Folder | Put here |
|---|---|---|
| Getting started | `docs/getting-started/` | what Didban is, the quick start |
| User guide | `docs/user-guide/` | one page per UI page; what you see and do |
| Operations | `docs/operations/` | install, configure and run on real hosts |
| Reference | `docs/reference/` | exact facts: keys, flags, endpoints |
| Project | `docs/` | development, contributing, changelog, design spec |

Every page is listed in `nav:` in `mkdocs.yml`; add new pages there.

Preview and check locally:

```sh
pip install -r requirements-docs.txt
mkdocs serve            # live preview at http://127.0.0.1:8000/didban/docs/
mkdocs build --strict   # what CI runs: any broken link or warning fails
```

Conventions:

- Link to other pages with **relative `.md` paths** (`../reference/cli.md`),
  never absolute URLs to the site, so `--strict` can check them.
- Put shell commands in fenced `sh` blocks, one block per command that can
  run on its own.
- Write what is true of the code. When a behaviour is a known gap, say so and
  list it in [Development](development.md#m1-scope-and-known-gaps).
- Use admonitions (`!!! note`, `!!! warning`) sparingly, for things a reader
  must not miss.
- Keep `docs/superpowers/` for design notes. Only the spec is published.

## Releasing

1. Move the `Unreleased` entries in `CHANGELOG.md` under a new
   `## [x.y.z] - date` heading, merge to `main`.
2. Tag that commit and push the tag:

    ```sh
    git tag vX.Y.Z && git push origin vX.Y.Z
    ```

The release workflow checks the tag format, that the commit is on `main`,
that the changelog section exists and that CI passes, then publishes linux
amd64/arm64 tarballs, `SHA256SUMS` and `ghcr.io/erfuun/didban:X.Y.Z`.
