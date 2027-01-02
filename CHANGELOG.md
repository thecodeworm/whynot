# Changelog

This project follows [Semantic Versioning](https://semver.org). Before 1.0,
a minor version may change how commands behave.

## Unreleased

## 0.8.0 - 2027-01-03

### Added
- `whynot show NAME` prints one saved recording without running its command
  (by @kaz004, #115).
- `whynot clean --older-than 7d` deletes only old recordings and keeps newer and
  damaged ones (by @anubrat1606, #77).
- When the log offers no clue, `whynot summary` explains exit 137 (SIGKILL)
  and exit 143 (SIGTERM) (by @NabilcodHu7360, #63).
- Unknown commands now suggest a close command name without running it
  (by @abarnaanbazhagan2727, #68).
- A clue when a server cannot be reached: a name that could not be looked up, or a
  port where nothing listens (by @cxi09l, #103).
- `explain` warns when PATH holds a literal `$HOME`, `${HOME}`, `$PATH`, or `~`,
  which cron does not expand (by @code-with-rajatkapoor, #40).
- A clue when a script is there, but the program on its `#!` line is not
  (by @SamsonEnochRepos).
- `whynot sudo` checks how a command copes with the variables that sudo changes, without
  calling sudo or changing accounts (by @priyanshusharan-cmd).
- `whynot diff --json` prints setup differences with `first` and `second` values,
  keeping secrets hidden (by @jasonjose007).
- A clue for certificate errors from curl, Go and Python, with a separate one for an
  expired certificate. It never suggests switching the check off (by @riju-talk).
- JSON reports include an unproven `clue` and a list of `odd_characters` in the script
  (by @raunaksahahere).
- When a command is not found here either, the report suggests `./` for a program in
  this folder, or says that only your own shell knows an alias or a function
  (by @sankariganesh).
- Startup file and line hints for Bun, Deno and conda environment folders that are
  missing from PATH (by @piyushkumarr16).
- A clue that names the variable when a shell says it is not set, for bash,
  dash, zsh and BusyBox messages (by @cxi09l, #102).
- A clue when a program may be damaged or built for another processor or
  operating system (by @SuNeK9).
- Clues when a program cannot start because a shared library is missing, on
  Linux and Mac, or because it was built for a newer Linux
  (by @SamsonEnochRepos).
- Clues when Docker cannot be reached, or this account may not use it,
  including the new messages of Docker 29 (by @SamsonEnochRepos).
- Clues when a program needs a screen, such as a browser or Matplotlib, or
  when `TERM` is not set (by @SamsonEnochRepos).
- The GitHub Action exposes `exit-code` and `clue` for later steps.
  `whynot summary --clue-file FILE` also saves the clue separately (by @sam2900).
- `record`, `explain`, `env` and `diff` work on Windows, also for batch files. Test
  runs have no terminal there, and `cron`, `ci`, `ssh` and `sudo` do not work yet (by @Kukzze).
- Clues for Python `UnicodeEncodeError: 'ascii' codec` errors and shell
  `setlocale` warnings, leading with `LC_ALL` updates or unsetting `LC_ALL`
  and keeping warnings from hiding more specific clues such as a missing
  program. Thanks to Rishi Yadav (@Rishi9105), in #142.
- Clues when cmd or PowerShell cannot find a program, naming the missing program
  in `summary` and `explain` (by @salamrocky123, #170).

### Changed
- whynot runs your command fewer times when two or more differences cause a failure
  together. It no longer tests the same mix of differences twice (by @Kukzze).
- For a systemd service, the fix for a folder, umask, open-file limit or variable that
  should not be set is now a line for the unit file. In GitHub Actions, the fix for a
  folder is `working-directory:` (by @krishnapareekx, #33).
- `chmod`, `chown`, `mkdir`, `comm`, `od`, `paste`, `basename`, `hostname`, `uptime`
  and `script` are now known to differ between Mac and Linux
  (by @rahulagnihotri51, #111).
- The clue that bash syntax ran under sh now covers more of sh's error messages
  (by @jay23606, #95).

### Fixed
- On FreeBSD, `record` saves error output again, `diff <(...)` works, and `ci`
  finds bash in /usr/local/bin (by @riju-talk, #10).
- `diff` and `explain` show the part of a long value where the two sides differ, so
  two values that differ only near the end no longer look the same (by @cxi09l, #96).
- A long error line from your command, such as one that starts with a very long path,
  is now shortened in the middle, so the reason at its end still shows
  (by @anubrat1606, #156).
- A program on a disk mounted with `noexec` no longer gets the advice to use
  `chmod`. The clue names the disk instead (by @SamsonEnochRepos).
- `diff` and `--list` now say when PATH has the same folders in a different order, or
  lists one a different number of times (by @jay23606, #97).
- A command that sudo runs is no longer treated as one over ssh, and gets fixes that
  fit sudo (by @s1reyash, #99).
- Startup file clues for fish also look in `conf.d`, and no longer say that only a
  terminal loads fish's files (by @kushagraks-io).
- Recording and replay agree on exit 126 when a script interpreter path
  runs through a regular file or a symlink loop. A missing interpreter
  still reports 127 (by @sunxiuguo, #161).
- `diff` and `--list` now show differences in host name, operating system
  and processor (by @Sirwagya, #98).
- `whynot cron --json` includes the warning about `%` in `setup_notes` when
  you pass a command directly. BusyBox cron has no such warning.
  Fixed by Muhammad Usama (@MUHAMMADUSAMA64874) in #100.
- Shell values with octal escapes now round-trip when the escaped byte is
  followed by a digit (by @Aditya-ha11).
- Shell values beginning with `=` are quoted safely for Zsh (by @Aditya-ha11).

## 0.7.0 - 2026-12-28

### Added
- A screenshot of the GitHub Action report is now in the README
  (by @Rishi9105).
- `whynot` now records, compares, and tests stack (`-s`), address-space (`-v`),
  file-size (`-f`), process (`-u`), and core-file (`-c`) resource limits
  (by @vimalsamdramathanvs).
- Recipes for cron, systemd and Git hooks are now in the documentation
  (by @mayursureshnair).

### Changed
- `whynot explain` says which recording is missing or shows the latest pass and
  fail if the commands differ (by @kushagraks-io).
- Explain that invalid `--timeout` values need a unit, with examples
  (by @sam2900).

### Fixed
- `whynot` names the missing program when `timeout` or `nohup` reports that it
  could not run the command (by @shumaimai).
- `whynot` names the missing program when `make` or `xargs` reports that it
  could not find it (by @namanraii).
- A terminal set to `TERM=dumb` no longer gets color or progress escape codes
  (by @iblamedev).

## 0.6.0 - 2026-12-27

### Security
- `cron`, `ci`, `ssh` and `summary` hide a variable that holds a copy of a secret
  from another one. `record`, `env` and `diff` already did.
- Secrets inside a longer value are found, such as `password=...` in connection
  settings and `Authorization: Basic ...`, and so are copies of just that part.
- More is hidden in error messages: any kind of `Authorization`, API key headers
  and options, cookies, and passwords with spaces in them. Color codes or the
  words "not found" in the same line no longer keep a secret from being hidden.
- What you give with `--input` is hidden when the command repeats it.
- A secret that is not valid UTF-8 made whynot crash and print it.
- Before running a recording you give as a file, whynot names variables in it that
  can run other code, such as `BASH_ENV`, `LD_PRELOAD` and an unusual `SHELL`. It
  also shows code line by line, so a second command cannot look like a comment.
- A fix never puts a strange variable name where a shell or crontab could run it.
- If others could write to the folder in `WHYNOT_DIR`, whynot makes it private when
  it holds only recordings. Recordings of another account in it are left out.
- `whynot clean` also deletes damaged recordings, which can still hold something
  private.
- `--json` and saved recordings write invisible and control characters as `\u202e`,
  so that printing them cannot change your terminal or the text around them.

### Added
- Clues for a refused SSH key and for a host key that is not trusted.
- More bash-only commands are recognized when `sh` runs them, such as `mapfile`,
  `let` and `set -o pipefail`.
- fish completion offers every option, as bash and zsh do.
- `--json` has a new `setup_notes` field: what whynot assumed about cron or ssh.
- whynot compiles for FreeBSD. Nobody has run the tests there yet.

### Changed
- `cron` and `ssh` follow the system they run on: Debian, Ubuntu, Fedora, Alpine
  and macOS all start a job a little differently. This covers PATH, `USER`,
  `/etc/environment`, `/etc/default/locale`, umask, and what cron does with a `%`
  or a backslash.
- `whynot ssh` now stands for ssh alone. It says what su would not have.
- Before giving an answer, whynot runs the broken and the fixed setup more times, in
  mixed order. A command that fails now and then was often given a cause that has
  nothing to do with it. A quick command now runs about twice as often as before.
- `cron`, `ci` and `ssh` never say "it works there" without running the command
  there, or when the folder or the open-file limit could not be recreated. The exit
  code is then 3.
- `whynot help` with an unknown command exits with 2, not 0.
- Releases are published only after their files are signed and checked, and versions
  such as v1.0.0-rc.1 are marked as prereleases.

### Fixed
- `whynot record` runs `./job.sh` by that name, not by its full path. A script that
  looks at `$0` could pass or fail only because of whynot.
- A program made for another kind of machine gives exit code 126 and an error. It
  was run as a script.
- whynot skips programs in PATH that your account may not run, as shells do.
- In a terminal, `whynot record` passes on Ctrl-C and Ctrl-\ signals that were sent
  to whynot alone.
- Closing the terminal while whynot tests a command ends the test run too. On Linux,
  so do programs that the command started in a session of their own.
- `whynot record -o` replaces the file in one step. When it could not make the file
  private, it left it empty.
- Text that is not UTF-8 is kept exactly in recordings, so the answer is right. It is
  in a new `raw` field. A fix says when it cannot show a value in full.
- `whynot diff`, `explain` and `summary` refuse a named pipe. They waited forever.
- The GitHub Action no longer changes your own variables. One named `version`, `run`,
  `tmp` or `setup` could reach your command with another value. Exported shell
  options are kept too.
- The action's `whynot-path` can be a relative path together with
  `working-directory`.
- The action's report starts on its own line when your command left an unfinished
  line in the job summary.
- A terminal title that is never finished no longer hides the rest of the output in
  the report.
- `whynot` recognizes Node `spawn` errors with `ENOENT` without assuming that
  the program is missing; the working folder may be the cause too. Thanks to
  @Lazorisnotgood, in #79.
- On Debian and Ubuntu, whynot blamed variables that cron there does set, and missed
  that it does not set `USER`.
- On Debian and Ubuntu, bash loads the first part of `.bashrc` over ssh. whynot said
  that it does not.
- On Alpine, cron passes on the variables it was started with, and leaves `%` alone.
- `whynot record` finds programs when `PATH` is not set, as the system does.
- A `TZ` that is set but empty means UTC.
- The suggested fix is right for line breaks, quotes, spaces at the ends, `%`,
  exported functions, and for the shell of a step in GitHub Actions. For a script that
  is not found, it no longer suggests a line inside that script.
- An extra folder in PATH is no longer called a different order.
- "Why:" only names a startup file that your shell reads and that is clear about it.
- whynot says so when it cannot recreate the open-file limit.
- A progress bar is not taken for a question, and "Press any key to continue..." is.
- Clues no longer suggest a folder for a missing header file or an `scp` error, a
  `#!/bin/bash` line that is there already, installing something that is not a program,
  or `shellcheck` for a script of the system.
- Clues about paths follow a `cd` in the script and paths with spaces in them.
- Clues about permissions give the right reason for a file that is not a program, for
  `chown`, and for setting the clock.
- Odd characters are found in a script run as `sh -e job.sh`. Curly quotes in longer
  text are left alone, and a data file with Windows line endings is not blamed on the
  script.
- Windows line endings are recognized in the error from macOS.
- Tab completion offers no whynot options after `--`.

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
