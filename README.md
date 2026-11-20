# aiport

Move your [Claude Code](https://claude.com/claude-code) sessions from one machine to another
(e.g. Windows PC ↔ Mac) and pick them up with `claude --resume`.

```
aiport export            # on the machine you are leaving  (alias: depart)
# move the .aipt file however you like: cloud drive, scp, USB stick
aiport import x.aipt     # on the machine you are landing on (alias: land)
claude --resume
```

aiport is a single static binary with no runtime dependencies.

## What it does, and what it doesn't

- It lists your Claude Code projects with sessions, dates, models and token usage.
- It packages the sessions of a project into a `.aipt` file. On import, it installs them on
  another machine and rewrites the paths for the new location.
- It does **not** sync source code. Use git for that. Clone the repository on both machines.
- It does **not** put sessions in git, and you shouldn't either. Transcripts can contain
  command output, file contents and secrets. `.aipt` files are just as sensitive, so move
  them privately.
- It does not handle `CLAUDE.md` and other instruction files. They live in your repository.

## Commands

```
aiport list                         list projects with a summary   (alias: board)
aiport info [project]               show the sessions of a project
aiport export [project] [-o file]   create a .aipt package         (alias: depart)
aiport import <file.aipt> [--to dir] [--resume [id]]               (alias: land)
```

`[project]` is an index from `aiport list`, a project name or a path. If you omit it,
aiport uses the project that contains the current directory.

Every command accepts `--json` for machine-readable output. `list` and `info` are read-only.

### export

```
aiport export stilo -o ~/Dropbox/stilo.aipt
aiport export 2 --session 8250729b        # a single session (ID or prefix)
aiport export --no-file-history           # leave out file checkpoints
aiport export --no-memory                 # leave out the project auto-memory
```

The package also carries the project's auto-memory (`~/.claude/projects/<project>/memory`,
with `MEMORY.md`), which the sessions refer to.

### import

```
aiport import stilo.aipt                  # finds the local clone through the git remote
aiport import stilo.aipt --to ~/dev/stilo
aiport import stilo.aipt --dry-run        # verify the package, show what would happen
aiport import stilo.aipt --resume         # then run `claude --resume` on the latest session
```

Before writing anything, the import checks the SHA-256 of every file in the package. Each
file is written atomically. Re-importing the same package does nothing.

aiport needs to know where the clone is on this machine. It looks first in the current
directory, then in the Claude Code projects that have the same `origin` remote. If it can't
find exactly one match, pass `--to`.

**Conflicts.** A session may already exist locally with different content, for example
because you continued it on both machines. By default, the import stops and writes nothing.
Choose what to do with `--on-conflict skip` (keep the local session) or
`--on-conflict overwrite` (replace it). Overwritten files are first copied to
`~/.claude/aiport-backups/`.

**Memory** is merged, not replaced: missing memory files are added. A memory file that
differs locally is kept, and aiport tells you. With `--on-conflict overwrite`, aiport
replaces it and keeps a backup. `--no-memory` leaves the local memory alone.

`--resume` needs the `claude` command in `PATH`. Everything else works without Claude Code
installed.

## How paths are rewritten

The package contains exact copies of the session files. Paths are rewritten only on import,
when aiport knows the destination:

- Absolute paths inside the project root become paths in the local clone, with the right
  separators. For example, `C:\Users\me\stilo\src\x.ts` becomes
  `/Users/me/dev/stilo/src/x.ts`.
- Paths into the Claude Code data folder (`~/.claude/...`) are remapped as well.
- All other paths are left alone.
- Unknown JSON fields, field order and malformed lines are kept as they are.

## The `.aipt` format

An `.aipt` file is a ZIP archive:

```
manifest.json                 formatVersion, source machine, project root, git remote,
                              Claude Code version, sessions and SHA-256 of every file
sessions/<id>.jsonl           transcripts, byte-for-byte
sessions/<id>/...             subagent transcripts and large tool results
file-history/<id>/...         file checkpoints used by rewind (optional)
project/memory/...            the project's auto-memory (optional)
```

## Caveats

- Claude Code's session format is internal and undocumented, so it can change between
  versions. aiport parses it leniently and records the Claude Code version in each package.
- Memory files are copied as they are: paths written inside them are not rewritten.

## Building

```
go build ./cmd/aiport
go test ./...
```

Releases are built with [GoReleaser](https://goreleaser.com) for macOS, Linux and Windows
(amd64 and arm64).

## License

[MIT](LICENSE)
