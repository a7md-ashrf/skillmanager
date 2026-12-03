# skillmanager

A Go 1.24+ terminal tool that finds every agent skill on a machine and switches
them off/on **without ever deleting anything**. `skillmanager` (TUI) or
`skillmanager list`; `off`/`on`/`restore`; `status`; `doctor`; `scan`; `glyphs`;
`version`. See `README.md` + `docs/skillmanager-architecture-and-design.md`
(long-form) + `docs/reliability-and-hardening-roadmap.md` (hardening) +
`docs/agent-usage.md` (agent contract).

## What it does

A **skill** = directory with `SKILL.md` (YAML frontmatter: `name`, `description`,
`license`, `compatibility`, `allowed-tools`, `metadata`; unknown ignored) **or** a
bare `.md`. Agents read skills from fixed folders. skillmanager manages
**sources**, not agents. **One mutation:** move a skill in/out of a quarantine,
journaled + reversible. Nothing rewritten; nothing deleted. Disabling a source
affects **every agent reading it**.

## Core model (read before editing)

- **One snapshot** `catalog.Catalog`. **One construction site** `app.Load`
  (`app.LoadFresh`/`Reload`). **One mutation.** CLI + TUI render the same catalog.
- **Sources, not agents.** `Source` {`Key`, `Provider`, `Scope`, `Path`, `Agents`,
  `ReadOnly`, `Unclaimed`, `Skills`}. `Scope`=user|project|admin. Source key =
  `scope:abs-path`. `Provider` owner vs `Agents` readers (`compat`; shared `§5.2`).
- **Discovery** (`internal/discover`): provider table `providers.toml` (embedded
  + `~/.config/skillmanager/providers.toml`); **not a `switch`**. `managed_paths`
  excludes agent-managed subtrees (Cursor `~/.cursor/skills-cursor`).
  Project roots + monorepo `project_scan_depth`. **Standalone**: any `SKILL.md`
  folder under `$HOME` is a one-skill source unless claimed/managed. **Symlinked**
  skill dirs + symlinked `.md` discovered; **manage link not target**; broken
  links skipped + warning; loops can't hang; inode + `EvalSymlinks` dedup;
  target claiming. `[[extra_source]]`. `scanDir`: file-form `*.md`, dir-form
  `SKILL.md`, grouping (≤3), root `SKILL.md` skipped, warnings as data. Home walk
  + prune + excluded state/config/projects. 
- **Cache** `internal/cache` (`scan.json`, TTL `cache_ttl` 9h, `cache_ttl=0`
  off): key `app.fingerprint` + `cache.SourceSig`. **ordering:** open + recover
  journal → `fingerprint` → `cache.Load`/`Save` same key; no re-derive on clean
  cache. `app.fingerprint` includes discovery-root mtimes. `SourceSig`=stat source
  roots + parents + `SKILL.md` + skills + skill parents mtime+size sorted;
  invalidate add/remove/edit + sibling sources; `off`/`on`/`status` always fresh;
  `r`/`--refresh`.
- **Scan is parallel** `scanParallel` bounded; Phase A parallel / Phase B serial
  merge preserving order-sensitive `claimed` + deterministic output + `warnMu`.
- **Frontmatter** `internal/skill`: no-header OK; unterminated→body+error;
  `allowed-tools` seq or csv. **Sanitize** `internal/sanitize`: strip ANSI CSI/OSC
  + C0/C1; flatten multiline; applied once at display (names, desc, paths, link
  targets, warnings, preview body; **CLI text**; TUI). JSON remains truthful.
- **Catalog** `Finalize`: clear previously-attached disabled rows then re-attach;
  disabled row `SkillFromEntry`; **file-form** `Dir`=parent `Entry`=origin no
  synthesized `SKILL.md`; dir-form `Entry`=`SKILL.md`; `Symlink`; `Description`;
  `ModTime`; `Disabled.State`; **orphan source** path `e.SourcePathOf()`
  (`source_path`/`source_key`, not `Dir(Dir(...))`); patch-in-place not append;
  idempotent; sort; `recount`; `Filter`. `catalog.AgentMatches` shared helper;
  `Readers`/`Shared`.
- **Journal v2** `internal/journal`: JSON `{"version":2,"entries":[…]}`; atomic +
  fsynced (`fsx.WriteFileAtomic` temp→fsync→rename→dir-fsync); **v1 read +
  migrate** (state→disabled, source_path←source_key, missing fp→unverified,
  one-time `journal.v1.bak`); **unknown version rejected**; `journal.Version`.
  `Entry`: id, `state`, skill_name, description, source_key, source_path,
  provider, scope, project, origin_path, store_path, strategy, kind, symlink,
  files, bytes, fingerprint, mod_time, disabled_at, updated_at. id
  `sha256(source_key+item)[:12]`. 

### Two-phase journal + concurrency (safety-critical; don't break)

- **Cross-process `internal/lockfile`** (`journal.lock` sibling; Unix `flock`,
  Windows `LockFileEx`, build-tagged) + in-process mutex. **Lock held across
  move + journal writes.** reload-under-lock. `WithLock`/`Tx`. Lock timeout
  (`10s`); **never write unlocked**; lock failure = **no move**. Reads always
  read current file; `journal.Recover` cheap.
- **`Disable`:** refuse early (already-off; Lstat; read-only dir `perm&0o200`;
  `fsx.Writable(parent)`; `Writable(quarantine-if-exists)`; collision:
  different→`restore --all`, identical→`ErrExists`). fingerprint `wantHP`
  (`fsx.HashTree`). → **`pending`** → `fsx.Move` (`rename` first; **cross-device
  copy + verify + remove**, modes preserved, `EXDEV`/`ERROR_NOT_SAME_DEVICE`;
  `CopyTree` applies modes after populate; never copy on non-EXDEV) → **origin
  gone** → verify (`got==wantHP`; **skip re-hash on atomic rename**; verify
  `copy`) → **`disabled`**. rollback + clear intent on any failure; two-phase
  under lock. `pending` never silent.
- **`Enable`:** reload `cur` under lock; **`damaged` never auto-restored**;
  store exists; `skillResolvable` (symlinked-dir target + `SKILL.md` resolves);
  origin must **not** exist; `Writable(origin-parent)`; **re-verify fingerprint**
  (`ErrDamaged`, keep both, don't restore); → `restoring` → `MkdirAll` → move +
  verify → `Delete` + prune emptied quarantine (never root). `RestoreAll` tries
  every, reports per-entry, skips `damaged`. 
- **`journal.Recover`:** `VerifyCheap` (always; `pending`/`restoring` deep;
  clearly-missing reconcile; never downgrade `pending`; nothing auto-deleted) vs
  `VerifyDeep` (+`HashTree`; `status`, `doctor --fix`, `on`). `app.Load`/`Reload`
  reconcile first; `pending`/`restoring`/`damaged` surfaced; `doctor`. **No
  `--force`.** No auto-delete. `applyToggle` reload + one `Finalize` + read once.
  `RecoverMatchingWith` deep-verifies only selected entries (`status`) while cheap
  reconciliation still covers all.
- **`fsx.HashTree`:** sorted paths + root + `mode.Type()` + **`mode.Perm()`** +
  content sha256 + symlink target; **symlink root hashes link target string only**
  (we move only the link); no arbitrary depth truncation. `fsx.Writable` uid/gid/ACL
  + platform. **`ErrDamaged`.**

### Quarantine layout
`<quarantine>/<scope>/<provider>/<source>-<hash6>/<safe-name>-<item-hash6>`;
deterministic; readable; collision-safe; `SafeSegment`. `symlink` moves link.

### CLI (stable contract; see docs/agent-usage.md + roadmap §Appendix C)
`list`, `off`, `on`, `restore`, `status`, `scan`, `doctor`, `glyphs`, `version`,
`tui`, `help`. `--json`. **exit `0`/`1`/`2`.** invalid `--scope` exits `2`.
`off`/`on`: `--scope`,
`--provider` (owner) **vs** `--agent` (reader; refuse shared unless
`--all-readers`; `on` inherently global), `--all`, `--dry-run`, `--json`
`{action,dry_run,results,errors}` result `{skill,scope,provider,source,state,
origin,store_path,affects_agents,requires_restart,shared,...}`. `status` fresh.
`doctor --json --fix`. **non-interactive, no stdin, no prompts.** **Interspersed
flags** `parseFlags`. **No per-agent toggling** (P3); no `--force`. No MCP (P2-2).
- **P1-5 honest shared:** `--agent` ≠ `--provider`; `--all-readers`; affected
  agents; TUI shared marker + pill.
- **Read-only** sources refused; TUI `a` skips read-only; `off`... 

### TUI
bubbletea 3-pane (Sources/Skills/Preview) + glamour; exact integer layout;
`TestViewFitsEveryTerminalSize` + `TestViewPaintsFullBlackCanvas`; black canvas;
adaptive `theme.go`; `internal/icons` Nerd+ASCII (`auto|nerd|ascii|none`,
`SKILLMANAGER_ICONS`, `glyphs`); sanitized; **`space`/`x`, `a`, `u` (capped
`undo_depth`, **reload journal before toggle+undo**, **async I/O in `tea.Cmd`;
all catalog mutation/swaps in `Update`**, single `Finalize`, `applyToggle`
patch+Finalize; reload builds a fresh `*app.App` and swaps it in `Update`),
`r`, `/`, `e`(`$EDITOR`/`$VISUAL`→vi via `tea.ExecProcess`), `o`, `?`, quit
`q`/`esc`/`ctrl+c`, filter-esc; collapse by key; cursor preserved; `m.undo`.**
`requires_restart`.

### Config
`~/.config/skillmanager/config.toml` (`SKILLMANAGER_CONFIG`); `providers.toml`.
Defaults; **no dead keys.** `home_scan_depth=-1`, `project_search_depth=3`,
`project_scan_depth=3`, `cache_ttl=9h`, `project_roots`, `icons`, `undo_depth=50`,
`quarantine`, `prune`, `extra_source`. **Removed** `watch`, `preview`,
`toggle_strategy`, `walks_up`. XDG honored; `xdg`. `~`.
Relative `quarantine` paths are config-file-dir-relative and made absolute;
journal `StorePath`s are absolute; legacy relative entries are resolved safely
when the copy can be found and reported by `doctor` when not.
**State:** `journal.json`, `journal.lock`, `journal.v1.bak`, `disabled/`,
`scan.json` (cache), state/config/cache XDG dirs.

## Architecture / filesystem seam

`cmd/skillmanager` → `cli` → `app` → {`discover`,`journal`,`toggle`,`icons`,
`catalog`,`cache`,`lockfile`,`config`,`xdg`,`sanitize`,`skill`,`fsx`,`detect`,
`lockfile`}; `tui`. Deps inward. `internal/fsx.FS` **only** fs access
(Read/Walk/Hash/Rename/Mkdir/Symlink/Readlink/**Writable**/Chmod/WriteFileAtomic
+ `Move`/`CopyTree`/`TreeSize`/`HashTree`/`Exists`/`SafeSegment`/`ShortHash`);
testable on `t.TempDir()`. **platform `*_unix.go`/`*_windows.go`** (`writable`,
`crossDevice`, `lockfile`). `os` only inside `fsx`. `syscall` only platform.

## Build / test / lint (run `make check` — the gate)

```bash
go build ./...                 # GOOS=windows/darwin/linux compile checked
go test ./...                  # + go test -race ./...
go vet ./...
gofmt -l .                     # empty
make check                     # gofmt + vet + test + race + build
make build / make test / make vet / make fmt
```

CI `.github/workflows/ci.yml` (macOS+Linux test/race/vet/fmt/build; Windows
compile). No network. Table-driven tests; `t.TempDir()` + `HOME`/`XDG_*`
redirected; **`go test -race`**; reproduce→failing test→fix; rollback tests;
**GOOS=windows compiles; not runtime-tested.**

## Conventions / invariants — keep

- **One `fsx.FS` seam.** New op → method. Platform → build-tagged files.
- **One snapshot; one construction site; one mutation.** No second model.
- **New mutation → two-phase journal + lock + reload-under-lock + rollback + test.**
  Never write without lock; never auto-delete quarantine; `damaged` visible.
- **No dead config keys.** **No `switch` for agents** → `providers.toml`
  (`managed_paths`). New glyph → `internal/icons` only. New colour → `theme.go`.
- **Sanitize untrusted** before render. **Journal v2**; reject unknown version;
  `Recover`. **Stable CLI contract; honest shared-reader semantics.** 
- **Docs match behavior** (README + design + roadmap + agent-usage + this file).
  **Fixed safety order.** Keep `gofmt`, `go vet`, tests green. No drive-by.

## Current state (implemented)

P0/P1 + most P2 from roadmap **done**; `make check` green; Windows compiles.
**Optimization pass** (previously `docs/optimization-plan`, removed):
01 tiered `Recover` cheap/deep; 02 `app.load` recover→fp→cache ordering + `fp`
v2; 03 `cache` v2 + `SourceSig` mtime; 04 skip re-hash on `rename`, verify
`copy`; 05 `scanParallel` Phase A/B `claimed`-preserving + `warnMu`; 06 TUI
async reload + single `Finalize` + patch (`applyToggle`); 07 `Writable(parent)`
+ keep `perm&0o200` for dirs + `Enable` parent + `isReadOnly`; 08 symlinked-dir
`skillResolvable`. **NOT:** P2-2 MCP; `--force`; Windows runtime; P3. (No
`docs/optimization-plan`, no `TASKS.md`.)
