# Contributing

Setup, tests and the dev stack are in [docs/development.md](docs/development.md).
Before opening a PR, run the Go and web checks listed there; CI runs the same.

- Keep `gofmt -l .` empty and `go vet ./...` clean.
- Add or update tests with behaviour changes.
- Add a line under `## [Unreleased]` in `CHANGELOG.md`.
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
