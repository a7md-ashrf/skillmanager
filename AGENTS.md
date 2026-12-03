# Contributing to skillmanager

Go 1.24+. No network needed. Build/test/vet/fmt:

```bash
make check        # gofmt check + go vet + go test + go test -race + go build (the gate)
make build        # go build -o skillmanager ./cmd/skillmanager
```

Conventions (see `docs/skillmanager-architecture-and-design.md` §15):

- **Every filesystem call goes through `internal/fsx.FS`.** New filesystem
  operation → a method on `fsx.FS`. Platform-specific bits → build-tagged files
  (`*_unix.go` / `*_windows.go`); keep `GOOS=windows go build ./...` green.
- **One snapshot** `catalog.Catalog`; **one construction site** `app.Load`;
  **one mutation**: move a skill in/out of quarantine. New mutation → two-phase
  journal entry, cross-process `journal.lock`, reload-under-lock, rollback, test.
- **No dead config keys.** A key must work or be removed.
- New agent → `internal/discover/providers.toml`, never a `switch`. Add
  `managed_paths` for agent-managed subtrees.
- New glyph → `internal/icons` only (Nerd + ASCII). New colour → `theme.go`.
- **Sanitize untrusted strings** (`internal/sanitize`) before rendering names,
  descriptions, paths, symlink targets, warnings, preview bodies.
- **Journal v2** (`internal/journal`): `pending`/`disabled`/`restoring`/`damaged`;
  never write without holding the lock; `Recover` reconciles; unknown versions
  rejected; `journal.v1.bak`; atomic + fsynced writes. Never auto-delete
  quarantine content.
- Tests: table-driven where possible; `t.TempDir()` homes with `HOME`/`XDG_*`
  redirected; `go test -race ./...`.
- Docs: README + design doc must match behavior (see roadmap §8); agent contract
  in `docs/agent-usage.md`.
