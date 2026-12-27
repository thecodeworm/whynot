# Recipes

Copy one of these into your own files. `record` runs your command once, as it
would run without whynot. `env` runs nothing. `explain` and `cron` run a
command many times, so do not use them on a deploy.

The examples use `/home/sam` as the home folder and `backup.sh` as your
command. Change them to match your machine, and find your own copy of whynot
with `command -v whynot`. cron and systemd do not look in your home folder or
in `~/.local/bin`, so write the full path to whynot and to your command.

## A crontab line

Add this line with `crontab -e`:

```
*/15 * * * * /home/sam/.local/bin/whynot record -- /home/sam/bin/backup.sh
```

It records the job as cron ran it, so `whynot explain` can find what is
different when the same job passes in your terminal.

## A systemd service

Save this as `/etc/systemd/system/backup.service`. Then run
`sudo systemctl daemon-reload` and `sudo systemctl start backup`.

```
[Unit]
Description=Backup

[Service]
Type=oneshot
ExecStart=/home/sam/.local/bin/whynot record -- /home/sam/bin/backup.sh

[Install]
WantedBy=multi-user.target
```

systemd starts a job without a terminal and with a small set of variables, and
the recording keeps that setup.

## A Git hook

Save this as `.git/hooks/pre-commit` and make it executable with
`chmod +x .git/hooks/pre-commit`:

```sh
#!/bin/sh
exec /home/sam/.local/bin/whynot record -- /home/sam/project/check.sh
```

Editors run git with a short PATH and without your shell startup files, so a
hook that passes in your terminal can fail there. Commit from your terminal,
then from your editor, and run `whynot explain`. `exec` passes your command's
exit code on to git.

## Docker

Run this from the folder with your code:

```
docker run --rm \
  -v "$PWD":/work -w /work \
  -v "$(command -v whynot)":/usr/local/bin/whynot:ro \
  --user "$(id -u):$(id -g)" \
  python:3.12 \
  whynot env -o /work/container.json

whynot diff container.json
```

Replace `python:3.12` with your own image. The first command saves the
container's setup and runs nothing. `diff` then compares it with your own
shell. `--user` keeps the file yours, because a saved setup is readable only
by its owner.

## GitLab CI

Put `whynot env` at the top of the job whose failure you want to see:

```yaml
test:
  script:
    - curl -fLo whynot https://github.com/thecodeworm/whynot/releases/latest/download/whynot-linux-amd64
    - chmod +x whynot
    - ./whynot env
    - ./test.sh
```

The job log then shows the runner's folder, PATH and variables before your
command runs.

## Before you share

A saved setup, and the output of `whynot env`, can hold private details: your
user name, machine name and folders. Secrets are hidden by pattern, which can
miss some. Read the file or the log before you commit it or paste it in an
issue.
