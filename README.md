# skillmanager

A terminal tool that finds every agent skill on your machine (provider paths, unclaimed `skills/` roots, standalone `SKILL.md` folders, symlinks; agent-managed subtrees excluded) — Claude Code,
OpenCode, Codex, Cursor, Copilot, Gemini CLI and friends — shows them in one
tree, and switches them off and on with lazygit-style keys.

Skills are directories containing a `SKILL.md`. Agents discover them by looking
in fixed folders, so "off" means *the folder is not where the agent looks*.
skillmanager does that by moving the skill into a quarantine, recording the move in
a journal, and moving it back on request. Nothing is ever deleted.

```text
 󰍒 skillmanager  ✔ 6 on  ✘ 0 off   6 skills · 4 sources · 10 projects   󱎫 211ms
──────────────────────────────────────────────────────────────────────────────────
╭────────────────────────────╮╭───────────────────────────────────────────────╮
│▌ Sources             󰅐   3 ││  Skills  OpenCode  󰈲 web                      │
│▌󰅐 󰀄 User scope         2 ││▌ ✔ smart-agent-workflow  A disciplined plan…  │
│   └ 󰘧 Claude Code       2 ││  ✔ token-economy          Minimize tokens  ⚿  │
│   └ 󰘧 OpenCode          4 ││  ✘ deploy-notes           disabled — old flow │
│ 󰅐 󰀄 7aseb  Rust          4 ││                                               │
│   └ 󰘧 OpenCode          4 ││                                               │
╰────────────────────────────╯╰───────────────────────────────────────────────╯
╭──────────────────────────────────────────────────────────────────────────────╮
│  Preview  smart-agent-workflow                                               │
│  # smart-agent-workflow                                                      │
│  > A disciplined plan -> implement -> verify -> review loop …                │
│  user · opencode · 1 file                                                    │
╰──────────────────────────────────────────────────────────────────────────────╯
 space toggle   a all off   u undo   / filter   e edit   r rescan   ? help   ✔ 2 on
```

## Install

```bash
make install          # go install ./cmd/skillmanager
# or
go build -o skillmanager ./cmd/skillmanager
```

Requires Go 1.24+. Builds on macOS, Linux, and Windows; only macOS/Linux are exercised in CI (Windows compiles; not tested). Nerd Font glyphs are the default; use `--icons ascii` or
`icons = "ascii"` in the config if your font lacks them (`skillmanager glyphs`
prints the whole table so you can check). The TUI uses adaptive colours, so it
reads well on light and dark terminals.

Design notes, architecture and the engineering decisions behind the code live in
[`docs/skillmanager-architecture-and-design.md`](docs/skillmanager-architecture-and-design.md).

## Use

```bash
skillmanager                       # interactive TUI
skillmanager list                  # table of every skill and where it lives
skillmanager list --json           # same, machine-readable
skillmanager list --off            # only disabled skills
skillmanager off deploy-notes      # disable by name (asks to narrow if ambiguous)
skillmanager on deploy-notes       # restore it
skillmanager status <name>          # enabled/disabled/pending/damaged + which agents read it
skillmanager restore --all         # restore every restorable skill (damaged entries are reported and skipped)
skillmanager restore --list        # what is currently disabled
skillmanager doctor                # sources, agents per source, projects, permissions, journal health
skillmanager scan                  # full rescan and a summary (--cached: don't scan)
skillmanager glyphs                # icon table with codepoints
```

`off` and `on` accept `--scope user|project|admin`, `--provider <id>`, `--all`
(when a name matches more than one directory), `--dry-run`, and `--json`.
Shared directories need honest semantics: **`--provider` selects which source to
act on; `--agent <id>` filters to sources that agent reads.** Disabling a source
affects *every* agent that reads it; `off`/`on` refuse a `--agent` request on a
shared source unless `--all-readers` is passed, printing the full reader list.
`on` is inherently global. Affected agents are shown in the result.

`skillmanager status <name> [--json]` reports `enabled`/`disabled`/`pending`/
`damaged`, where it lives, and which agents read it (fresh scan). See
[docs/agent-usage.md](docs/agent-usage.md) for the agent contract.
`skillmanager doctor [--json] [--fix]` reports journal path/version/lock,
states, damaged entries, and applies only safe recovery repairs.

### Keys

| Key | Action |
| --- | --- |
| `j` / `k`, `↓` / `↑` | move |
| `h` / `l`, `←` / `→` | collapse / expand, or switch pane |
| `tab` | switch between the source tree and the skill list |
| `space`, `x` | toggle the selected skill |
| `a` | switch off every skill in view |
| `u` | undo the last toggle |
| `/` | filter by name or description, `esc` clears the query |
| `e` | edit `SKILL.md` in `$EDITOR` |
| `o` | open the skill folder |
| `r` | rescan now, replacing the scan cache |
| `g` / `G` | first / last row |
| `?` | help |
| `q`, `esc`, `ctrl+c` | quit |

## What it knows about agents

Discovery paths are data (`internal/discover/providers.toml`), so a new agent is
a config entry, not a code change:

| Directory | Read by |
| --- | --- |
| `~/.claude/skills`, `.claude/skills` | Claude Code, OpenCode, Cursor, Copilot |
| `~/.agents/skills`, `.agents/skills` | Codex, OpenCode, Cursor, Gemini CLI, Copilot, pi |
| `~/.config/opencode/skills`, `.opencode/skills` | OpenCode |
| `~/.cursor/skills`, `.cursor/skills` | Cursor |
| `~/.copilot/skills`, `.github/skills` | GitHub Copilot |
| `~/.gemini/skills`, `.gemini/skills` | Gemini CLI |
| `~/.codeium/windsurf/skills`, `.windsurf/skills` | Windsurf |
| `~/.roo/skills`, `.roo/skills` | Roo Code |
| `~/.pi/agent/skills`, `.pi/skills` | pi |

Because the folders are shared, skillmanager manages **sources**, not agents: each
row names the directory and the agents that read it, so disabling
`~/.claude/skills` visibly affects Claude Code *and* the tools that read it too.

Project-scoped skills are found by walking each configured project root down to
`project_search_depth` (so `~/projects/client/app` is found even when `client`
is not a repo), and by starting from the current git repository.

The rest of your home directory is searched too: any directory named `skills` or
`skill`, and any folder holding its own `SKILL.md`, is surfaced as "unclaimed"
however deeply it is nested (unless it is inside an agent-managed subtree listed
in a provider's `managed_paths`, e.g. Cursor's `~/.cursor/skills-cursor`, or
already claimed by a provider). Symlinked skill directories and symlinked `.md`
files are discovered; **the symlink is managed, never its target**; broken
symlinks are skipped with a warning; symlink loops cannot hang the scan. That walk is what makes the tool honest — and it is
why scans are cached for **9 hours** in `~/.cache/skillmanager/scan.json`. Press
`r` (or pass `--refresh`) to replace the cache with a fresh walk; `scan` scans by
default and `scan --cached` prints a valid cached snapshot when one exists.
The cache is dropped automatically when your config, provider table or journal
changes, when discovery roots change, and when a known source root, source
parent, or `SKILL.md` changes (mtime+size) or a sibling source is added/removed;
only the 9h TTL + `r`/`--refresh` cover anything mtime can't see.

## Configuration

`~/.config/skillmanager/config.toml` (all keys optional):

```toml
home_scan_depth    = -1               # -1 whole home, 0 disables, n bounds it
project_search_depth = 3              # how deep to look for projects in a root
project_scan_depth = 3                # monorepo nesting
cache_ttl          = "9h"             # reuse a scan for this long ("0" disables)
project_roots     = ["~/code", "~/dev", "~/projects"]
icons             = "auto"            # auto | nerd | ascii | none
undo_depth        = 50               # TUI undo history depth
quarantine        = ""                # default $XDG_STATE_HOME/skillmanager/disabled; relative paths are config-dir-relative and made absolute
prune             = ["node_modules", "target", "dist", ".venv"]

# treat an extra directory as a source
[[extra_source]]
provider = "claude-code"
scope    = "user"
path     = "~/work/skills"
```

Override the file with `SKILLMANAGER_CONFIG=/path/to/config.toml` (handy for tests
and scripts).

## How a toggle works

1. The skill directory is fingerprinted (every path + mode type + permission bits
   + content hash + symlink target).
2. A durable `pending` journal entry is written **before** touching the
   filesystem, under a cross-process lock (`journal.lock`).
3. It is moved to `$XDG_STATE_HOME/skillmanager/disabled/<scope>/<provider>/<source>/<skill-name>-<hash>`
   with `rename`, falling back to a verified copy across filesystems (modes
   preserved).
4. The result is verified against the fingerprint; a mismatch rolls the move back.
5. Only then is the entry marked `disabled` (atomic write + fsync; lock held
   throughout). If journaling fails, the move is rolled back. An interrupted
   toggle is reconciled on next load (`pending`/`restoring`/`damaged` states);
   ambiguous states are reported, never auto-deleted. See `skillmanager doctor`.
6. `on` reverses it: the quarantined copy is checked against its recorded
   fingerprint, origin must not already exist, refusing to overwrite anything
   that reappeared; `restore --all` restores every restorable entry and reports damaged ones.

Safe for concurrent use from a TUI and a chat agent at once. Read-only sources
are refused instead of failing mid-move, and most agents build their skill list
at startup, so skillmanager reminds you to restart the session.

## Development

```bash
make check    # gofmt check + vet + test + race + build (the release gate)
make test     # go test ./...
make vet
make fmt
```

CI runs test, race, vet, formatting check, and build on macOS + Linux; a
Windows compile job builds `GOOS=windows`.

Layout: `cmd/skillmanager` is a thin entrypoint; `internal/app` wires discovery,
journal and toggler together; `internal/discover` owns the provider table and
filesystem scanning; `internal/toggle` owns reversible moves; `internal/tui` is
the bubbletea front-end; `internal/catalog` is the snapshot everything renders
from. Every filesystem call goes through `internal/fsx.FS`, so tests run against
a temp directory.
