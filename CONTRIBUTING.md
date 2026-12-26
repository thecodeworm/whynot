# Contributing

The most useful thing you can send is **a real failure whynot did not explain.**
Open an issue with the smallest script that shows it.

## Changing the code

```
go test ./...        # with Go
./build.sh test      # with only Docker; also runs on your Mac if you have one
```

- Every fix needs a test that fails without it. Most are a few lines in the
  table in `places_test.go`: a script, the setup it runs in, and the answer.
- Keep pull requests small, one change each.
- For a new command or option, open an issue first.

whynot must never guess. If it cannot prove a cause by running the command, it
says so, or labels it a clue.

## Where things are

| File | What it does |
| --- | --- |
| `main.go` | commands and options |
| `snapshot.go` | recording a setup, hiding secrets, saving |
| `run.go` | running a command in a recreated setup |
| `explain.go` | comparing setups and finding the smallest cause |
| `places.go` | what cron, CI and ssh look like |
| `notes.go`, `report.go`, `json.go` | explaining the answer |

## Releasing

Update `CHANGELOG.md`, then push a tag such as `v0.2.0`. GitHub Actions tests,
builds, signs and publishes it.
