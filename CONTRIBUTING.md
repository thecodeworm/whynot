# Contributing

The most useful thing you can send is **a real failure whynot did not explain.**
Open an issue with the smallest script that shows it.

## Your first contribution

1. Pick a [good first issue](https://github.com/thecodeworm/whynot/contribute).
   Each one names the file to change and how to test it.
2. Comment that you want it, and **wait until you are assigned**. If you go quiet
   for two weeks, someone else can take it.
3. Stuck? Ask on the issue, or open a draft pull request. Half-done is fine.

Good first issues are **only for people with no merged pull request here yet**, and
a check on each pull request enforces that. After your first,
move on to [help wanted](https://github.com/thecodeworm/whynot/labels/help%20wanted).

Using AI is fine. You must have run the tests and be able to explain the change.

## Get assigned before you open a pull request

- **Every pull request needs an issue that is assigned to you.** Comment on the
  issue first, and start when a maintainer assigns you. No issue for it yet? Open one.
- Take one issue at a time. Ask for the next when your pull request is merged
  or closed.
- A pull request without an assigned issue, or for an issue that someone else
  has, may be closed without a review. This keeps two people from doing the
  same work.

This does not apply to maintainers and Dependabot.

## Set up

You need Git, and either Docker or [Go](https://go.dev/dl/) 1.26 or newer. On
Windows, the tests that need a Unix shell are skipped. WSL runs those.

Fork the repository on GitHub, then:

```
git clone https://github.com/YOUR-NAME/whynot.git
cd whynot
./build.sh test      # with only Docker; also runs on your Mac if you have one
go test ./...        # or this, with Go
```

There is nothing else to install. Go downloads the three small libraries whynot
uses. To try your change, run `go build` and then `./whynot`, or `./build.sh`
and look in `dist/`.

## Changing the code

Run these before you push. `./build.sh test` does all but the last one:

```
gofmt -l *.go              # must print nothing; gofmt -w *.go fixes it
go vet ./...
go test ./...
shellcheck build.sh demo/*.sh action/*.sh   # only if you changed a shell script
```

GitHub runs the same checks on your pull request, on Linux and macOS, and the tests
on Windows too. `GOOS=windows go vet ./...` shows if a change still compiles there.
A maintainer may have to approve the first run.

- Every fix needs a test that fails without it. Most are a few lines in the
  table in `places_test.go`: a script, the setup it runs in, and the answer.
- Keep pull requests small, one change each.
- For a new command or option, open an issue first.

whynot must never guess. If it cannot prove a cause by running the command, it
says so, or labels it a clue.

## Branches and pull requests

- Work on a branch, not on `main`. Name it after the kind of change and the
  issue: `fix/36-missing-path`, `feat/38-diff-json`, `test/50-completion` or
  `docs/45-json-output`.
- Write `Fixes #36` in the description, so the issue closes when it is merged.
- Fill in the checklist, and say which commands you ran.
- If you changed what people see, update the README, `man/whynot.1` and
  `CHANGELOG.md` too.
- After a review, push new commits to the same branch. Do not open a second
  pull request.

## How hard is it?

| Label | What to expect | SWoC | ECWoC |
| --- | --- | --- | --- |
| `difficulty: easy` | a small change in one or two places | Easy | Level 1 |
| `difficulty: medium` | several places, or some digging first | Medium | Level 2 |
| `difficulty: hard` | a big change, or needs deep knowledge of a system | Hard | Level 3 |

The last two columns are for people here with Social Winter of Code (SWoC) or
Elite Coders Winter of Code (ECWoC). Everyone else can ignore them, along with
the `SWoC27`, `Easy`, `Medium` and `Hard` labels. You do not need to be
in a program to take an issue.

## Where things are

| File | What it does |
| --- | --- |
| `main.go` | commands and options |
| `snapshot.go` | recording a setup, hiding secrets, saving |
| `snapshot_unix.go`, `snapshot_windows.go` | what `snapshot.go` needs from the system: variables, owners and links |
| `run.go` | running a command in a recreated setup |
| `run_unix.go`, `run_windows.go` | what `run.go` needs from the system: finding and ending programs, signals, limits and terminals |
| `orphans_linux.go`, `orphans_other.go` | ending programs that a test run leaves behind |
| `explain.go` | comparing setups and finding the smallest cause |
| `places.go` | what cron, CI and ssh look like |
| `system.go` | which cron and login setup this system has |
| `notes.go`, `report.go`, `json.go` | explaining the answer |
| `report_unix.go`, `report_windows.go` | lines to copy into a shell of the system |
| `missing.go` | missing folders and broken links |
| `sudo.go` | sudo and root errors |
| `options.go` | options that differ between machines |
| `hidden.go` | characters in a script that look normal but are not |
| `percent.go` | what cron does with a `%` |
| `secrets.go` | finding and hiding secrets |
| `permission_unix.go`, `permission_windows.go` | files that this account may not use |
| `summary.go` | the report the GitHub Action writes |
| `action.yml`, `action/` | the GitHub Action. Test it with `action/test.sh /path/to/whynot` |

## Releasing

Update `CHANGELOG.md` and the default `version` in `action.yml`, then push a tag
such as `v0.3.0`. GitHub Actions tests, builds, signs and publishes it.

A published release can never be changed, so it stays a draft until the files are
signed. If a job fails before that, run the failed jobs again.

When the release is out, move the tag people use the action with:
`git tag -f v0 v0.3.0 && git push -f origin v0`.

## For maintainers

- Label an issue `good first issue` only if it names the file, shows how to see
  the problem, and needs no design decision.
- Give each issue one `difficulty:` label. Until SWoC ends on March 30, 2027, also
  add `SWoC27` and the matching `Easy`, `Medium` or `Hard`.
- To let someone else take a `good first issue`, add `newcomer-exception` to the pull request.
- Credit people by name in `CHANGELOG.md`.

Everyone here follows the [code of conduct](CODE_OF_CONDUCT.md).
