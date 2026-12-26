# whynot

**It works in your terminal. It fails in cron. whynot tells you why, and proves it.**

![whynot finds the one difference that breaks a script in cron](demo/demo.gif)

Your terminal and cron differ in dozens of ways. Most do not matter. whynot
runs your command with different mixes of those differences until it finds the
smallest set that makes it pass.

## Install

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
[releases page](https://github.com/thecodeworm/whynot/releases).

Tab completion: `source <(whynot completion zsh)`, or `bash`, or
`whynot completion fish | source`.

## Use it

**Will it work there?** Find out now, without waiting for cron or pushing a commit:

```
whynot cron -- ./backup.sh       # in cron
whynot ci -- ./test.sh           # on a clean CI machine, like GitHub Actions
whynot ssh -- ./check.sh         # over ssh or su, where .bashrc does not load
```

These imitate each place on your own machine. Nothing connects anywhere.

**It works in one place and fails in another.** Record it in both, then ask:

```
whynot record -- /full/path/backup.sh     # where it works
whynot record -- /full/path/backup.sh     # where it fails (cron, an editor, an AI agent)
whynot explain
```

In a crontab, use the full path to whynot, because cron has a very short PATH.
`record` passes through your command's output and exit code.

**Just show me what is different.** This runs nothing:

```
whynot env -o ci.json            # there
whynot diff ci.json              # here
```

Or put `whynot env` at the top of a CI job to print its setup, with secrets hidden.

**The command asks a question?** Nobody can answer it in cron or CI, and whynot
will tell you so. To look for other problems too, give it the answer:
`whynot cron --input y -- ./cleanup.sh`.

**Shell code:** use `-c`, as in `whynot cron -c 'source .env && ./run'`. It runs
with whatever `$SHELL` is set to.

## What usually breaks

| In your terminal | There | You see |
| --- | --- | --- |
| nvm, pyenv, Go or Homebrew is in PATH | cron has only `/usr/bin:/bin` | `command not found`, exit 127 |
| You are in the project folder | cron starts in your home folder, CI at the top of the checkout | `No such file or directory` |
| bash or zsh runs it | cron uses `sh`, which is dash on Debian and Ubuntu | `[[: not found`, `unexpected operator` |
| Your local time zone | CI machines use UTC | dates off by a day |
| There is a terminal | there is none | hangs, or a prompt that fails |
| `.bashrc` exported a variable | cron, CI, ssh and su do not load it | `parameter not set` |

whynot checks all of these and proves which one it is.

## Careful: it runs your command many times

Often 10 to 40 times. Do not use `explain` or `cron` on a deploy, a payment, or
anything that should happen once. whynot asks before running anything.
`--list` only shows the differences and runs nothing.

## What it checks

Environment variables, PATH folders and their order, the starting folder, the
shell, the time zone, whether there is a terminal, umask, and the open-file limit.

## What it cannot do

- **Find causes outside that list,** such as a missing file, the network, or
  different program versions on two machines. It says "Not explained" instead
  of guessing.
- **Fully compare two machines.** You can copy a recording over from CI
  (`record -o run.json`) and run `whynot explain good.json bad.json`, but
  settings that only make sense on the other machine are listed, not tested.
- **Match a real CI machine exactly.** `whynot ci` assumes only basic programs
  are installed. Hosted runners have many more.
- **Replay piped input.** If you ran `cat data | whynot record -- ...`, the test
  runs get no input.
- **Run on Windows.**

## In scripts

Add `--yes` to skip the question and `--json` for output a program can read.

| Exit code | `cron`, `ci`, `ssh` | `explain` |
| --- | --- | --- |
| 0 | it works there | cause found |
| 1 | it fails there | |
| 2 | wrong usage, or you said no | same |
| 3 | no clear answer | same |

`record` always exits with your command's own code.

## Secrets

Values that look like passwords, tokens or keys are never saved or printed.
This works by pattern, so it can miss some. The command itself is saved as you
typed it. Check a recording before you share it, and only run `explain` on
recordings you trust, because it runs the command inside them.

Recordings stay in `~/.whynot`, readable only by you. `whynot clean` deletes
them. Nothing is ever sent anywhere.

## Build

With Go: `go build`. With only Docker: `./build.sh`, then look in `dist/`.
Run the tests with `./build.sh test`.

See [CONTRIBUTING.md](CONTRIBUTING.md) to help out. The best thing to send is a
failure whynot could not explain.

## How it works

It uses [delta debugging](https://en.wikipedia.org/wiki/Delta_debugging), the
idea behind `git bisect`, on the differences between two runs. Before giving an
answer, it runs both the broken and the fixed setup again to rule out luck.

MIT license.
