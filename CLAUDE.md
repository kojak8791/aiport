# aiport

Command-line tool that **moves Claude Code sessions from one machine to another**
(e.g. Windows PC ↔ Mac), so that a conversation started on one machine can be continued
on another with `claude --resume`.

Open source project.

## Language

Code, identifiers, comments, CLI messages, documentation and commit messages are in
**English**.

## Scope: what it does and what it does NOT do

**It does:**
- list the Claude Code projects on the machine;
- show per-project information: number of sessions, dates, models used, tokens consumed;
- export the sessions of a project to an `.aipt` package;
- import an `.aipt` package on another machine, adapting the paths.

**It does NOT (settled decisions, do not reopen them):**
- **Sync source code.** Code is synced with git, period. No home-made versioning.
- **Put sessions in git, ever.** Neither in the project repository nor anywhere else.
  Transcripts can contain command output, file contents and secrets.
- Handle instruction/context `.md` files (`CLAUDE.md` etc.): they live in the repository
  and travel with git.
- Provide a built-in transport (for now): it produces a file, and the user moves it however
  they like (cloud drive, scp, USB stick).

## Stack

- **Go**, developed on Windows and macOS (Apple Silicon).
- A single static binary, no runtime dependencies for the end user.
- Cross-compiled for macOS (arm64, amd64), Linux (amd64, arm64), Windows (amd64, arm64).
  Releases with GoReleaser (`.goreleaser.yaml`) via GitHub Actions; distribution through
  Homebrew, Scoop/winget planned.
- Minimal dependencies: the CLI module is **stdlib only** (subcommands use `flag`). Propose
  before adding any dependency.
- The desktop GUI is a **separate module** in `gui/` (`github.com/kojak8791/aiport/gui`,
  `replace` to `../`), built with [MyGO](https://mygo.run) (native UI, no cgo): its
  dependencies never reach the CLI's `go.mod`. Run its tests from `gui/` (`go test ./...`
  at the root does not include it).

## Architecture

```
aiport/
  cmd/aiport/          # CLI: argument parsing, output, colors, animations; thin layer
  internal/core/       # all the logic: discovery, session parsing, statistics,
                       # export/import, path rewriting. No user I/O.
  internal/claudecli/  # invokes the external `claude` command, behind an interface
  gui/                 # desktop app (own go.mod, MyGO): drop an .aipt, preview, import
  testdata/            # ANONYMIZED session fixtures
```

Rules:
- **The core never prints and never reads stdin.** It returns data structures and errors.
  The desktop app in `gui/` sits on top of the same core.
- Long operations (`Export`, `Import`, `ReadTranscript`) take a `context.Context` and stop
  cleanly when it is cancelled; `Export` and `Import` report `Progress` events (phase,
  files, bytes) through an optional callback. The CLI cancels them on Ctrl-C.
- `ReadTranscript` streams a session as simplified messages for display (blocks of text,
  thinking, tool use/result; images without data; optional truncation). Read-only.
- **Every command supports `--json`** for machine-readable output.
- Paths are always handled with `path/filepath`, never by string concatenation.
  Mind separators, drive letters (`C:\`) and case sensitivity on Windows and macOS.

## Commands

```
aiport list [--all]                     # projects with a summary   (alias: board)
aiport info [project]                   # session details
aiport export [project] [-o file]       # create an .aipt           (alias: depart)
aiport import <file.aipt> [--to <repo-dir>] [--on-conflict ...] [--dry-run] [--resume [id]]
                                        #                           (alias: land)
aiport version
```

`[project]` can be an index from `list`, a name or a path. If omitted and the cwd is inside
a project, the current project is used.

`list` and `info` are **read-only**: they must never modify anything under `~/.claude`.

### Terminal output

- Colors and animations only when stdout is a terminal; never with `--json` or when piped.
- Opt-outs: `--no-color` / `NO_COLOR`, `--no-anim` / `AIPORT_NO_ANIM`; `FORCE_COLOR` forces
  colors. On Windows, ANSI processing is enabled through `syscall` (no dependencies).
- `export` plays a takeoff animation and `import` a landing one, while the work runs; the
  animation is erased afterwards so only the summary remains. `version` shows the logo.
- Colored tables use the custom `table` renderer (not `tabwriter`, which miscounts ANSI codes).

## Claude Code session format

The format is **internal and undocumented**: it can change between Claude Code versions.
Verified on Windows with Claude Code 2.1.309–2.1.329 (November 2026); still to be
double-checked on macOS.

- Sessions live in `~/.claude/projects/<encoded-path>/<session-id>.jsonl`
  (on Windows `%USERPROFILE%\.claude\projects\...`). `CLAUDE_CONFIG_DIR` overrides `~/.claude`.
- The folder name is the project's absolute path with every character outside
  `[A-Za-z0-9]` replaced by `-`. **The encoding is lossy: never decode it.** The real path
  is read from the `cwd` field of the JSONL records.
- The drive letter keeps the case `claude` was started with (both `C--...` and `c--...`
  exist): on import, an existing folder is reused with a case-insensitive match.
- `cwd` can be a subfolder of the project: the root is the most frequent `cwd` whose
  encoding matches the folder name (walking up to the git repository root).
- Every line is a JSON object. Common fields: `type`, `sessionId`, `cwd`, `timestamp`,
  `gitBranch`, `version`, `message`. Many record types exist (`user`, `assistant`,
  `ai-title`, `mode`, `cost-state`, `api-request`, `file-history-snapshot`, ...).
  The session title is the last `ai-title.aiTitle`.
- Assistant messages carry `message.model` and `message.usage` (`input_tokens`,
  `output_tokens`, `cache_creation_input_tokens`, `cache_read_input_tokens`).
- **Deduplicate by `message.id` + `requestId`**: the same response appears on several lines
  (one per content block) with identical `usage`; without deduplication tokens are counted
  several times.
- Next to `<id>.jsonl` there can be a folder `<id>/` with `subagents/agent-*.jsonl`
  (+ `.meta.json`) and `tool-results/*.txt`: they belong to the session and are exported.
- `~/.claude/file-history/<id>/` holds the backups used for rewind; `file-history-snapshot`
  records have `trackedFileBackups` keys with paths relative to the project root.
- `projects/<folder>/memory/` is the project auto-memory (`MEMORY.md` + topic files).
  Sessions refer to it, so it is exported (project-level, not per session) and merged on
  import. `sessions-index.json` (older format) is a project extra: listed by `info`, not
  exported.
- Claude Code deletes transcripts older than `cleanupPeriodDays` (default 30, judged by
  mtime) at startup: imported files therefore get the import time as mtime.

Parsing principles:
- **Tolerant parser**: malformed lines or unknown types are skipped with a warning, they
  never block.
- **Preserve unknown fields**: when a JSONL is rewritten, nothing we do not know may be lost.
  The rewriter only replaces JSON string tokens; key order, numbers and malformed lines
  stay byte-identical.
- Streaming reads (line by line): sessions can be large.

## Integration with the Claude Code CLI

aiport may invoke the `claude` command **from the outside**, as a child process. Nothing else.

- **Out of scope:** Claude Code hooks (SessionEnd etc.), slash commands, skills, MCP servers.
  aiport does not run inside a Claude Code session.
- **Optional:** aiport must work when `claude` is not installed (e.g. preparing a package on
  a machine without Claude Code). `claude` is looked up in PATH; if missing, the features
  that need it are disabled with a clear message and everything else works.
- The core does not depend on `claude`: invocation lives in `internal/claudecli`, behind an
  interface, so it can be faked in tests.

Uses:
1. `claude --version` → Claude Code version recorded in `manifest.json` (optional field,
   useful to handle format changes).
2. `aiport import <file> --resume [<session-id>]` → after the import, runs
   `claude --resume <session-id>` in the destination repository folder, passing
   stdin/stdout/stderr to the child process.
3. (Later, only on explicit user request) session summaries/titles with
   `claude -p ... --output-format json`. It consumes tokens: never by default.

Check the flags in `claude --help` of the installed version before using them.

## Project identity

The path changes between machines, the git remote URL does not.
- Project identity = URL of the `origin` remote, normalized (https/ssh, trailing `.git`).
  It is read from `.git/config` directly, so git does not need to be installed.
- Fallback without a remote: name of the root folder.
- On import, the matching local clone is looked up (current directory first, then known
  projects); if not found or ambiguous, `--to` is required.

## The `.aipt` package

A **ZIP** archive with the `.aipt` extension:

```
manifest.json
sessions/<session-id>.jsonl     # UNTOUCHED copies from the source
sessions/<session-id>/...       # subagents, tool results
file-history/<session-id>/...   # rewind checkpoints (optional, --no-file-history)
project/memory/...              # project auto-memory (optional, --no-memory)
```

`manifest.json` contains:
- `formatVersion` (integer, starting at 1), mandatory;
- aiport version, creation date;
- source OS, architecture, hostname, path style, Claude home;
- original project root and encoded folder name;
- git remote (raw and normalized);
- source Claude Code version, if available;
- sessions with `sessionId`, size, **SHA-256**, dates, models, title;
- every file with path, kind, size, **SHA-256**, mtime.

Rules:
- Sessions in the package are **never rewritten**: rewriting happens only on import, when
  the destination is known. The package stays a faithful copy, and a rewriting bug is fixed
  by importing again.
- On import, every hash is verified before writing anything; unsafe paths are rejected.
- Newer `formatVersion` values go through adapters in `decodeManifest`.

## Import and path rewriting

- The project folder is named with the destination path encoded like Claude Code does.
- `cwd` and the absolute paths **inside the project root** are rewritten
  (e.g. `C:\Users\a\stilo\src\x.ts` → `/Users/a/dev/stilo/src/x.ts`), converting separators.
  Windows paths match case-insensitively, also with `/` or doubled `\\` separators.
- Paths outside the project root are **not touched**, with one exception under review:
  paths into the Claude data folder (`~/.claude/projects/<folder>/...` and `~/.claude/...`)
  are remapped to the destination's.
- Atomic writes (temporary file + rename). Never leave half-written files.
  Data files are written before transcripts.
- Work additively under `~/.claude`; anything overwritten is first backed up to
  `~/.claude/aiport-backups/<timestamp>/`.
- Success criterion: after the import, the session shows up in `claude --resume` on the
  destination machine and resumes without errors.

## Open decisions

- **Import conflicts**: a session with the same ID already exists on the destination
  (continued on both machines). Options: skip / overwrite / import as a copy.
  Do not decide alone: ask.
  Current state: by default the import fails without writing anything;
  `--on-conflict skip|overwrite` (overwrite keeps a backup). "Import as a copy" is not
  implemented (it requires new session IDs).
- Remapping of paths into `~/.claude` (see above): to be confirmed.

## Tests

- Fixtures in `testdata/` **anonymized only**: no real sessions with personal content in
  the repository.
- Unit tests for: tolerant parsing, token deduplication, git remote normalization,
  Windows ↔ Unix path rewriting (edge cases: drive letters, spaces, case, paths outside the
  root), package path validation, terminal tables and animations.
- Round-trip tests: export → import → content identical except for paths; re-import is a
  no-op; conflicts, skip, overwrite with backup; tampered packages are rejected.

## Roadmap

1. ~~`aiport list`, read-only, with the format verified on real files~~ (Windows done, macOS
   to verify).
2. ~~`aiport info`.~~
3. ~~`.aipt` format + `export` (with the Claude Code version in the manifest).~~
4. ~~`import` with path rewriting, then `--resume`.~~ Validated Windows → Mac: imported
   sessions resume with `claude --resume` (`aiport import --resume` still to try).
5. Multi-platform release (GoReleaser + GitHub Actions).
6. Possibly a TUI; later, support for other CLI agents (the name is deliberately agnostic).
