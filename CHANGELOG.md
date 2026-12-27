# Changelog

This project follows [Semantic Versioning](https://semver.org). Before 1.0,
a minor version may change how commands behave.

## Unreleased

### Fixed
- `whynot` recognizes Node `spawn` errors with `ENOENT` without assuming that
  the program is missing; the working folder may be the cause too.

## 0.5.1 - 2026-12-26

### Changed
- When an option is wrong, whynot now names it the way the help writes it and
  points to that command's help. Thanks to Haseem Ajaz (@haseemajaz), in #27.

### Thanks
- To whynot's first two outside contributors: @hudakjakub, whose fix for the fish
  shell came out in 0.4.0, and @haseemajaz, whose change is in this release.

## 0.5.0 - 2026-12-26

### Security
- Secrets in a command's error messages are hidden before they are saved or shown.
- More secrets are recognized: more kinds of tokens and webhook links, names such
  as `MYSQL_PWD` and `DOCKER_AUTH_CONFIG`, and variables that hold a copy of
  another secret.
- `whynot record` warns when the command itself looks like it holds a secret.
- Before running anything, `whynot explain` shows the whole command. A long one
  used to be cut off. It also shows when the two recordings hold different
  commands, or come from another machine.
- A recording can no longer send control characters to your terminal.

### Added
- A clue for files and folders that this account may not use, such as a log file
  that belongs to root because the script once ran with sudo.

### Fixed
- `whynot record` made the command ignore broken pipes, and undid `nohup`. It now
  leaves signals exactly as they were. This started in 0.3.0.
- `whynot record` passes on Ctrl-C and Ctrl-\ when there is no terminal, as when a
  CI job is cancelled, and also USR1 and USR2.
- `whynot record` still runs the command when the current folder was deleted.
- whynot no longer waits forever for a named pipe, or for a startup file that hangs.
- Recordings are found when the folder they are in has a `[` in its name.
- `--max-runs` and `--timeout` refuse numbers below 1.
- The suggested line for systemd is right for values with a `%`.

## 0.4.0 - 2026-12-26

### Added
- A clue when an error names a path whose folder does not exist, or a link that
  leads nowhere.
- Clues for sudo and root: a password nobody can type, an account that may not
  use sudo, and programs that sudo cannot find.
- A clue when a program does not know an option, such as `date -d` on a Mac, and
  for `sed -i`, which Macs and Linux write differently.
- When a script fails everywhere, whynot looks in it for characters that look
  normal but are not: Windows line endings, non-breaking spaces, invisible
  characters, curly quotes and long dashes. It also suggests shellcheck.
- A clue for errors that Windows line endings cause.

### Fixed
- When sudo asks for a password, whynot no longer suggests giving it `--input`.
- `whynot cron -c` now shows when cron would cut a command off at a `%`, and exits
  with 1. Before, it could say that the command works.
- The fish shell's "Unknown command" error is recognized. Thanks to @hudakjakub,
  the first outside contributor, in #23.

## 0.3.0 - 2026-12-25

### Added
- Install with Homebrew.
- A manual page, and a guide for people working on whynot with AI agents.
- A GitHub Action, `thecodeworm/whynot@v0`. It runs a command once and, if it
  fails, puts a clue on the job's summary page.
- `whynot summary` writes that report. It runs nothing.

### Fixed
- zsh completion did nothing on the first Tab when installed as a file.
- `whynot record` no longer waits for programs that the command leaves running.
- `whynot explain` now gives a clue from the recorded error when the command
  passes with the failing setup.

## 0.2.0 - 2026-12-25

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
