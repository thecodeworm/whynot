# Working on whynot

whynot finds out why a command works in one place and fails in another, and
proves it by running the command. It is a small Go program for Mac and Linux,
and in part for Windows.
Read [CONTRIBUTING.md](CONTRIBUTING.md) too: it has the file map and the rules
for issues and pull requests.

## Check your work

```
gofmt -l *.go          # must print nothing
go vet ./...
go test ./...
./build.sh test        # all of it with only Docker, plus natively on a Mac
```

One case: `go test -run 'TestPlaces/cron' -v .`

## Rules that must not break

- **Never guess.** A cause is only a cause if switching it alone made the
  command pass. Anything else is labeled a clue, or is "Not explained".
- **Never save or print a secret.** Values go through `isSecret` and `redact`,
  and output through `hideSecrets`, before they are stored or shown. Name the file and line, never the text.
- **Never run the user's command without asking.** Only `--yes` skips the
  question. `--list`, `diff` and `env` run nothing.
- **`record` must not change what it records.** Same output, same exit code,
  and a terminal stays a terminal.
- **Exit codes and `--json` fields are a contract.** Add, do not change. The
  README has the table.
- Recordings can come from another machine. Print their values through `clean`.

## Tests

- Every fix needs a test that fails without it. Most fit the table in
  `places_test.go`.
- Tests run the real program. Do not assume a tool is missing: CI machines have
  Node, Python and more. Use a made-up name such as `faketool`.
- Mac and Linux differ: `sh`, `date`, `echo` and `ps` all behave differently.
- On Windows, `needsUnix` skips a test and says what it needs. The tests for Windows
  are in `windows_test.go`.
- Give a run that has to time out at least 4 seconds. CI machines are slow.

## Style

- Standard library first. A new dependency needs a very good reason.
- Messages are short plain English. Say what happened, then what to do.
- A new command or option also needs: `usage` and `commandHelp` in `main.go`,
  `completion.go`, `man/whynot.1`, the README and `CHANGELOG.md`.

## Do not

- Pick up a `good first issue` for someone who already has a merged pull request
  here. Those are for newcomers.
- Publish a release or push a tag unless a maintainer asks.
