## What and why

## How it was checked

- [ ] `go vet ./... && gofmt -l .` (prints nothing) and `go test ./...`
- [ ] `cd web && bun test && bun run typecheck && bun run lint && bun run build` (if the UI changed)
- [ ] Docs and `CHANGELOG.md` (Unreleased) updated if behaviour changed
