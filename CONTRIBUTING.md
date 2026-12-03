# Contributing

Setup, tests and the dev stack are in [docs/development.md](docs/development.md).
The documentation is written in `docs/` and built with MkDocs; see
[docs/contributing.md](docs/contributing.md) for how to write and preview it.
Before opening a PR, run the Go and web checks listed there; CI runs the same.

- Keep `gofmt -l .` empty and `go vet ./...` clean.
- Add or update tests with behaviour changes.
- Add a line under `## [Unreleased]` in `CHANGELOG.md`.
- Update the pages under `docs/` when you change behaviour; CI runs `mkdocs build --strict`.
- Never commit keys, certificates or `deploy/dev/keys/`.

## Releasing

1. Move the `Unreleased` entries in `CHANGELOG.md` under a new `## [x.y.z] - date` heading, merge to `main`.
2. Tag that commit and push the tag:

   ```sh
   git tag vX.Y.Z && git push origin vX.Y.Z
   ```

The release workflow checks the tag format, that the commit is on `main`, that
the changelog section exists and that CI passes, then publishes linux
amd64/arm64 tarballs, `SHA256SUMS` and `ghcr.io/erfuun/didban:X.Y.Z`.
