# Changelog

What changed in each version of vfs, newest first. Older versions are listed on the [releases page](https://github.com/TrNgTien/vfs/releases).

## 1.4.2 - 2026-12-30

### Fixed

- In a git repository, vfs now skips files and folders that git ignores, such as virtual environments and worktrees in `.claude/worktrees`. Before, suggestions could point to a copy of a file from another branch. To search an ignored folder, pass it as the path. This needs `git` to be installed; without it, vfs works as before.

## 1.4.1 - 2026-12-30

### Fixed

- `vfs up` and `vfs serve --detach` now report an error and exit with a non-zero code when the server cannot start, for example because a port is already in use. Before, they printed "started". The check makes a successful start take half a second longer.

## 1.4.0 - 2026-12-30

### Added

- `vfs serve --detach` (`-d`) runs the server in the background, in its own session, so it keeps running after the terminal closes. It does the same as `vfs up`, and also accepts `--no-index`.

## 1.3.0 - 2026-12-30

vfs now remembers your code between searches, and suggests related symbols when nothing matches.

### Added

- **Local index.** Symbols are kept in a small SQLite database per repository, in `~/.vfs/index`. Only files that changed are parsed again. On two real repositories, repeated searches went from 587 to 25 ms and from 282 to 38 ms. The first search in a repository is slower than before (654 and 493 ms), because it builds the index.
- **Searches find more.** With a filter, vfs also finds non-exported functions, types, methods and constants in Go, JavaScript/TypeScript and Python. They are listed after the exported ones. In a replay of 78 past searches that had returned nothing, 57 now find the symbol; 8 did before this version.
- **Suggestions.** When nothing matches, vfs lists up to 10 related symbols under a `# no exact match` heading, ranked by the words in names, signatures and doc comments.
- **Optional embedding model.** `vfs model pull` downloads a 33 MB code model that also finds related names sharing no words with your search. It runs on your machine.
- `--no-index` for `vfs`, `vfs mcp` and `vfs serve`: parse everything again, with no index and no suggestions.
- `scripts/install-rules.sh` (or `make rules`) installs the vfs agent rule into Cursor, Claude Code, Windsurf, Cline and other AI tools.

### Changed

- **Go listings now include exported types**, such as `type Server struct { ... }`. Listings of Go code get longer.
- **Signatures are now stored on disk.** Earlier versions kept only scan statistics. The index holds the signatures vfs prints and the first line of doc comments, readable only by your user. Your code still never leaves your machine. Use `--no-index` to avoid the index, or delete `~/.vfs/index` at any time.
- **Building from source needs Go 1.25** (was 1.24). The pre-built Linux binaries need nothing.

### Upgrading

Restart any running vfs MCP server after installing. If you copied the agent rule into a project, install it again: it now explains how to read suggestions.
