# whynot

**It works in your terminal. It fails in cron. whynot tells you why, and proves it.**

![whynot finds the one difference that breaks a script in cron](demo/demo.gif)

Your terminal and cron differ in dozens of ways. Most do not matter. whynot
runs your command with different mixes of those differences until it finds the
smallest set that makes it pass.

## Install

**Homebrew**, on Mac or Linux. This sets up tab completion too:

```
brew install thecodeworm/tap/whynot
```

Or download it:

**Mac** (Apple Silicon; use `whynot-darwin-amd64` on Intel):

```
curl -fLo whynot https://github.com/thecodeworm/whynot/releases/latest/download/whynot-darwin-arm64
chmod +x whynot && sudo mv whynot /usr/local/bin/
```

**Linux** (use `whynot-linux-arm64` on ARM):

```
curl -fLo whynot https://github.com/thecodeworm/whynot/releases/latest/download/whynot-linux-amd64
chmod +x whynot && sudo mv whynot /usr/local/bin/
```

**With Go:** `go install github.com/thecodeworm/whynot@latest`

It is one file and needs nothing else. No `sudo`? Move it to any folder in your
PATH, such as `~/.local/bin`. To check a download, compare
`shasum -a 256 whynot` with `checksums.txt` on the
[releases page](https://github.com/thecodeworm/whynot/releases). To also prove
that this repository built it: `gh attestation verify whynot -R thecodeworm/whynot`.

Tab completion: `source <(whynot completion zsh)`, or `bash`, or
`whynot completion fish | source`.

## Use it

**Will it work there?** Find out now, without waiting for cron or pushing a commit:

```
whynot cron -- ./backup.sh       # in cron
whynot ci -- ./test.sh           # on a clean CI machine, like GitHub Actions
whynot ssh -- ./check.sh         # over ssh, without a terminal
whynot sudo -- ./check.sh        # with simulated sudo variables
whynot systemd -- ./check.sh     # as a systemd service (Linux)
```

These imitate each place on your own machine. Nothing connects anywhere. `cron` and
`ssh` follow the system you run them on, because cron on Debian, Fedora, Alpine and
a Mac does not start a job in the same way.

`whynot systemd` imitates a system service whose unit sets only `User=` to your
account (as root: a unit without `User=`). The service starts in `/`, with no
terminal, umask 022, 1024 open files and few variables. whynot asks the running
systemd for `PATH` and the locale. It does not read your unit files, so settings
such as `Environment=`, `ProtectHome=` or `PAMName=` are not part of the test.
It also cannot imitate that a service ignores `SIGPIPE`, or that its output goes
to the journal. These values were measured with systemd 255 on Ubuntu 24.04.

`whynot sudo` changes variables only. It keeps your folder and terminal and
uses placeholders for `SUDO_*`. It assumes Debian 12 or Fedora 41 defaults
on those systems. On macOS it keeps `HOME` and leaves `PATH` unchanged
because the default is unknown. Local sudo rules can differ.
It runs as your account, so it cannot test root permissions. Only give it
commands that do not elevate privileges. Try `whynot sudo --list -- ./check.sh`
to see the differences without running anything.

For example, `report.sh` runs `node --version`. It works in the terminal, because
`.bashrc` loads nvm. cron does not read `.bashrc`:

```
$ ./report.sh
v24.1.0
$ whynot cron --yes -- /home/sam/report.sh
4 differences found. 1 causes the failure:

  x PATH is missing /home/sam/.nvm/versions/node/v24.1.0/bin, so `node` is not found

The error it gives (exit 127):
  | /home/sam/report.sh: 2: node: not found

Why: PATH comes from ~/.bashrc line 2. Only a terminal loads that file.
Why: That folder belongs to one version from nvm. Update the path when you change version.

Proof: fixed it and nothing else, and the command passed (25 test runs)

Fix:
     - add this line at the top of your crontab:
       PATH=/usr/bin:/bin:/home/sam/.nvm/versions/node/v24.1.0/bin
```

For fish, startup-file clues also scan `~/.config/fish/conf.d/*.fish` before
`config.fish`. [Fish reads these files in non-interactive shells too](https://fishshell.com/docs/current/#configuration), so a terminal is not required. If two files set the same variable, whynot does not name a source.

**It works in one place and fails in another.** Record it in both, then ask:

```
whynot record -- /full/path/backup.sh     # where it works
whynot record -- /full/path/backup.sh     # where it fails (cron, an editor, an AI agent)
whynot explain
```

In a crontab, use the full path to whynot, because cron has a very short PATH.
`record` passes through your command's output and exit code.
If `explain` cannot find a matching pass and fail, it tells you which recording
is missing, or shows the latest pass and fail if they are different commands.

**Just show me what is different.** This runs nothing:

```
whynot env -o ci.json            # there
whynot diff ci.json              # here
```

Both `diff` and `--list` show a `machine` line when the host name, operating
system or processor differs.

Use `whynot diff --json ci.json` for a script, or `whynot diff --json first.json second.json`
to compare two saved setups. Each item in `differences` gives `kind`, `name`, `first`
and `second` in the text report's order. An unset value is `null`, secrets are
hidden, and no differences gives `[]`.

Or put `whynot env` at the top of a CI job to print its setup, with secrets hidden.

**The command asks a question?** Nobody can answer it in cron or CI, and whynot
will tell you so. To look for other problems too, give it the answer:
`whynot cron --input y -- ./cleanup.sh`.

**Shell code:** use `-c`, as in `whynot cron -c 'source .env && ./run'`. It runs
with whatever `$SHELL` is set to. With `cron -c`, give the code as it is in your
crontab: a `%` cuts it off there, unless you write `\%`. (Not on Alpine, where `%`
is a normal character.)

**Recipes:** ready-made lines for a crontab, a systemd service and a Git hook
are in [docs/recipes.md](docs/recipes.md).

## Inspect a recording

Use `whynot list` to find the name, then `whynot show NAME` to read the
saved command, time, place, exit code, last five error lines and setup.
It never runs the command. The name is required so the latest recording
is never displayed by accident. Check the setup before sharing it.

## In GitHub Actions

Run a command through whynot:

```yaml
- uses: actions/checkout@v7
- uses: thecodeworm/whynot@v0
  with:
    run: ./test.sh
```

If it passes, nothing changes. If it fails, the step fails with the same exit
code, and the job's summary page shows the end of the output and a likely
cause. With one failing run there is no proof, so it is labeled a clue.
For example, if `timeout` or `nohup` cannot find a program, the clue names it.

When a command is not found, the report suggests `./` for an
executable in the current directory. It also explains that aliases and shell functions are
only available in the interactive shell.

**The command runs once.** The action never uses `explain` or `cron`, so it is
safe for a deploy.

To also see what differs from your computer, save its setup where the command
works, commit the file, and point the action at it:

```
whynot env -o works.json
```

```yaml
- uses: thecodeworm/whynot@v0
  with:
    run: ./test.sh
    setup: works.json
```

![whynot GitHub Action job summary report showing exit code 127 clue and setup file message](Screenshot%202026-12-28%20234223.png)

Read `works.json` before you commit it. Secrets are hidden by pattern, which
can miss some, and it holds your user name, machine name and folders.

| Input | |
| --- | --- |
| `run` | The command. It runs with `bash -e`, like a `run` step. |
| `setup` | A file from `whynot env -o`. |
| `working-directory` | The folder to run in. |
| `version` | The whynot release to use. |
| `whynot-path` | A whynot program you already have, so nothing is downloaded. |

| Output | |
| --- | --- |
| `exit-code` | The command's exit code, including `0` on success. |
| `clue` | The clue from the report, or an empty string on success or when no clue is available. |

Give the step an `id` to use its outputs later. The clue can contain text
from the command, so pass it through `env` and quote it in the shell.

```yaml
- uses: thecodeworm/whynot@v0
  id: tests
  with:
    run: ./test.sh
- if: failure()
  env:
    CLUE: ${{ steps.tests.outputs.clue }}
  run: echo "$CLUE"
```

The Action uses `whynot summary --clue-file FILE` to save the clue separately
from the Markdown report. With an older whynot that lacks this option, the
report still works and the `clue` output is empty.

When the log offers no clue, exit 137 suggests SIGKILL (often a memory limit),
and exit 143 suggests SIGTERM (such as a cancellation or timeout).

Good to know:

- It works on Linux and macOS runners, x64 and arm64. Not on Windows.
- whynot is downloaded only after a failure, and checked against the release's
  `checksums.txt`. If that fails, you get no report, but the exit code is kept.
- The version is fixed for each release of the action, so a new whynot cannot
  change your job until you update.
- Errors and normal output are merged into one stream.
- `GITHUB_ENV` and `GITHUB_PATH` work. The command gets its own `GITHUB_OUTPUT`
  file. Its outputs stay private to the command.
- The summary repeats the last lines of the output. Secrets that GitHub or
  whynot recognize are hidden. Nothing is uploaded anywhere else.

## What usually breaks

| In your terminal | There | You see |
| --- | --- | --- |
| nvm, pyenv, Bun, Deno, a conda environment, Go or Homebrew is in PATH | cron has only `/usr/bin:/bin` | `command not found`, exit 127 |
| You are in the project folder | cron starts in your home folder, CI at the top of the checkout | `No such file or directory` |
| bash or zsh runs it | cron uses `sh`, which is dash on Debian and Ubuntu | `[[: not found`, `unexpected operator` |
| Your local time zone | CI machines use UTC | dates off by a day |
| `%` is a normal character | cron cuts the command off at the first `%` | nothing: the rest never runs |
| There is a terminal | there is none | hangs, or a prompt that fails |
| `.bashrc` exported a variable | cron, CI and su do not load it. ssh often does not, or stops at the check for a terminal | `parameter not set` |

whynot checks all of these and proves which one it is.

## Careful: it runs your command many times

Often 20 to 50 times. Do not use `explain` or `cron` on a deploy, a payment, or
anything that should happen once. whynot asks before running anything, and shows
the whole command. For a recording you give as a file, it also names variables
in it that can run other code, such as `BASH_ENV` and `LD_PRELOAD`.
`--list` only shows the differences and runs nothing.

## What it checks

Environment variables, PATH folders and their order, the starting folder, the
shell, the time zone, whether there is a terminal, umask, and the open-file limit.

## What it cannot do

- **Find causes outside that list,** such as a missing file, the network, or
  different program versions on two machines. It says "Not explained" instead
  of guessing. When the error itself says enough, it adds a clue, labeled as not
  proven: missing folders and broken links, a missing program on the `#!` line
  of a script, sudo passwords, files that
  belong to someone else, certificate errors, options that differ
  between Mac and Linux, locale errors and warnings (such as Python's ASCII
  codec error or `setlocale` warnings), and hidden characters or Windows line
  endings in a script. For `Exec format error` or `bad CPU type in executable`,
  the program may be damaged or built for another processor or operating system.
  Run `file ./tool` to see what `./tool` was built for. It also says when a
  shared library is missing, or the program was built for a newer Linux, and
  when Docker cannot be reached or this account may not use it, and when a
  program needs a screen or `TERM` is not set.
- **Fully compare two machines.** You can copy a recording over from CI
  (`record -o run.json`) and run `whynot explain good.json bad.json`, but
  settings that only make sense on the other machine are listed, not tested.
- **Match a real CI machine exactly.** `whynot ci` assumes only basic programs
  are installed. Hosted runners have many more.
- **See what crond was started with on Alpine,** if your account may not look. Jobs
  there get those variables, so whynot tells you what it assumed instead.
- **Replay piped input.** If you ran `cat data | whynot record -- ...`, the test
  runs get no input.
- **Keep the exact order of errors and output** when `record` sends both to one
  file. Nothing is lost, but a line can land slightly early or late.
- **Keep every ignored signal.** `record` keeps what `nohup` does, and an ignored
  Ctrl-C. If a script ignores another signal first, as with `trap '' PIPE`, the
  command gets it back.
- **End everything a test run starts, on a Mac.** A program that moves to its own
  session, as daemons do, keeps running after the test. On Linux whynot ends it, unless
  whynot was started by `exec` from a script with other programs in the background.
- **Do everything on Windows.** `record`, `explain`, `env` and `diff` work there, also
  for batch files. Install whynot with Go. `cron`, `ci`, `ssh`, `sudo` and `systemd` do not work yet.
  A test run has no terminal, so a difference in that is listed, not tested. Limits,
  file permissions, and the errors of `cmd` and PowerShell are not looked at. `-c`
  runs code with `cmd`, unless `SHELL` names another shell. A folder in `WHYNOT_DIR`
  is only as private as the one it is in.

Each "Not explained" answer has its own next step: see
[docs/answers.md](docs/answers.md).

## In scripts

Add `--yes` to skip the question and `--json` for output a program can read. In
`--json`, `setup_notes` holds what whynot had to assume about cron, ssh, sudo or systemd here.
For `whynot cron --yes --json -- date +%F`, it also warns that cron treats
`%` as a line break. BusyBox cron treats it literally.

The `clue` string and `odd_characters` list give unproven hints, separate from
`causes`. They are `""` and `[]` when there are no hints.

| Exit code | `cron`, `ci`, `ssh`, `sudo`, `systemd` | `explain` |
| --- | --- | --- |
| 0 | it works there | cause found |
| 1 | it fails there | |
| 2 | wrong usage, or you said no | same |
| 3 | no clear answer | same |

`record` always exits with your command's own code. For an executable script
whose interpreter cannot be started, `record` and replay report 127 if the
interpreter is missing, or 126 if its path runs through a regular file or a
symlink loop. In replay, this is the command's `exit_code` in `--json`.

## Secrets

Values that look like passwords, tokens or keys are never saved or printed.
That goes for variables, for copies of a secret in other variables, and for error
messages. What you type with `--input` is hidden too. It works by pattern, so it
can miss some. The command itself is saved as you typed it. Check a recording
before you share it, and only run `explain` on recordings you trust, because it
runs the command inside them.

Recordings stay in `~/.whynot`, readable only by you. `whynot clean` deletes
them, and `whynot clean --older-than 7d` only those made more than seven days
ago. Nothing is ever sent anywhere. If you set `WHYNOT_DIR`, give whynot a
folder of its own: it makes that folder private, and leaves out recordings that
belong to another account.

## Build

With Go: `go build`. With only Docker: `./build.sh`, then look in `dist/`.
Run the tests with `./build.sh test`.

## Contributing

New to open source, or here from a program such as Elite Coders Winter of Code
(ECWoC)? You are welcome. With Docker running, three commands get you started,
and you do not need Go:

```
git clone https://github.com/thecodeworm/whynot.git
cd whynot
./build.sh test
```

1. Read [CONTRIBUTING.md](CONTRIBUTING.md).
2. Pick something from the [Issues tab](https://github.com/thecodeworm/whynot/issues).
   [Good first issues](https://github.com/thecodeworm/whynot/contribute) are saved
   for your first pull request here.
3. Comment on it, and wait to be assigned before you open a pull request.

No time for code? The best thing to send is a failure whynot could not explain.

## How it works

It uses [delta debugging](https://en.wikipedia.org/wiki/Delta_debugging), the
idea behind `git bisect`, on the differences between two runs. Before giving an
answer, it runs both the broken and the fixed setup several more times, in mixed
order, to rule out luck. A command that fails now and then can still fool it, but
rarely.

MIT license.
