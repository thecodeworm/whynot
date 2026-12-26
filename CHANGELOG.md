# Changelog

This project follows [Semantic Versioning](https://semver.org). Before 1.0,
a minor version may change how commands behave.

## Unreleased

### Added
- `whynot ci` and `whynot ssh` check a command against a clean CI machine, or
  against ssh and su, where `.bashrc` does not load.
- `whynot env` and `whynot diff` save a setup and compare it with another,
  without running anything.
- `--input` answers a question the command asks. Without it, whynot now tells
  you the command is waiting for an answer.
- Time zones are compared even when `TZ` is not set.
- Answers say which startup file a variable or PATH folder comes from, and
  spot bash syntax that `sh` ran.
- `--json`, help for each command, and tab completion.

### Changed
- Exit codes: `cron` now exits 0 when the command works there and 1 when it
  fails there. "No clear answer" is 3.
- Scripts with no `#!` line run with bash when that is your shell, as they do
  in a terminal.

### Fixed
- `whynot clean --help` deleted all recordings instead of showing help.
- Saving over an existing file with `-o` kept its old permissions, so other
  users could sometimes read it.

## 0.1.0 - 2026-12-25

First release.
