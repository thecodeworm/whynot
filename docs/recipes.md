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

It records the job as cron ran it. Run
`whynot record -- /home/sam/bin/backup.sh` in your terminal too, then
`whynot explain` to compare the two recordings.

## A systemd service

Save this as `/etc/systemd/system/backup.service`. Then run
`sudo systemctl daemon-reload` and `sudo systemctl start backup`.

```
[Unit]
Description=Backup

[Service]
Type=oneshot
User=sam
ExecStart=/home/sam/.local/bin/whynot record -- /home/sam/bin/backup.sh

[Install]
WantedBy=multi-user.target
```

systemd starts a job without a terminal and with a small set of variables, and
the recording keeps that setup. `User=sam` runs it as you, so the recording
goes to your own `~/.whynot`; change `sam` to your own user name. Run
`whynot record -- /home/sam/bin/backup.sh` in your terminal too, then
`whynot explain` to compare the two recordings.

To check a command before you write the unit, without waiting:

```
whynot systemd -- /home/sam/bin/backup.sh
```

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

## Before you share

A saved setup, and the output of `whynot env`, can hold private details: your
user name, machine name and folders. Secrets are hidden by pattern, which can
miss some. Read the file or the log before you commit it or paste it in an
issue.
