# When whynot says "Not explained"

whynot calls something a cause only after it fixes that one thing and the
command passes. When it cannot prove a cause, it says so and says why. Each
answer below needs a different next step. The output is from real runs, and
every one of them exits with code 3 (no clear answer).

Run each example in an empty folder, with `whynot` on your PATH. The
`test run 1...` lines that whynot prints while it works are left out.

## The command fails here too

```
whynot ci --yes -- false
```

```
The command fails here too, so there is nothing to compare against.
Get it working here first.
```

**What it means:** before testing anything else, whynot ran the command again
in the setup where it had passed, on this machine, and it failed there too. If
the command does not pass in either setup, there is nothing to compare.

**What to try next:** get the command passing again where it used to. Check the
things it needs now: a program that was removed, a file that was deleted, a
folder that moved. Fix that, then record again.

## The failing setup was recreated, but the command still passes

```
printf '#!/bin/sh\n[ -f ready ] || exit 1\n' > job.sh
chmod +x job.sh
MODE=ci whynot record -o bad.json -- ./job.sh
touch ready
whynot record -o good.json -- ./job.sh
whynot explain --yes good.json bad.json
```

```
Not explained. With the failing run's setup recreated here, the command still passes.
So the cause is something else, like a file, the time, the network, or the machine.
```

**What it means:** whynot rebuilt the failing run's setup, the settings it
compares: variables, PATH, the starting folder, the shell, the time zone, the
terminal, umask and the open-file limit. Then it ran the command, and the
command passed. So the cause is not in any of those settings. In the example,
the `ready` file was missing when the job failed and present later; files are
not part of the setup whynot recreates.

**What to try next:** look at what whynot cannot copy: a file, the time, the
network, program versions, the machine. A line starting `A clue, not proven:`
may point at something in the error text, but whynot did not test it. Check it
yourself; do not treat it as the cause.

## The same setup gave different results

```
printf '#!/bin/sh\nn=$(cat count 2>/dev/null || echo 0)\necho $((n + 1)) > count\n[ $((n %% 2)) -eq 0 ]\n' > job.sh
chmod +x job.sh
whynot cron --yes --timeout 4s -- ./job.sh
```

```
Not explained. The same setup gave different results, so this command passes and fails at random
or changes something each time it runs.
```

**What it means:** the command passed and failed in the same setup, so the
setup is not what decides the result. It is random, or it changes something
each time it runs. In the example, `job.sh` writes a counter to a file, so it
passes every other run.

**What to try next:** make the command repeatable and record again: fix the
input or the seed, start from a fresh temporary folder, remove the file it
writes. Or find what changes between two runs: the time, a file, a random
value, the network.

## It did not finish in time

```
whynot ci --yes --timeout 2s -- sleep 10
```

```
The command did not finish in time here, so there is nothing to compare against.
If it is just slow, use a longer --timeout.
```

**What it means:** whynot stopped the command after the `--timeout` (30s by
default), so it had no result to compare. It did not see the command fail; it
saw it still running.

**What to try next:** give it a longer `--timeout`. If the command waits for an
answer, give the answer with `--input y`; whynot prints that line when it saw a
question.

## It stops to ask a question

```
printf '#!/bin/sh\nprintf "Delete old backups? [y/N] "\nread -r a\n[ "$a" = y ]\n' > job.sh
chmod +x job.sh
whynot cron --yes --timeout 4s -- ./job.sh
```

```
The command stops to ask a question:

  Delete old backups? [y/N]

Nobody can answer that in cron or CI. If the command has an option like --yes, -y or
--non-interactive, use it there.

To check for other problems too, give whynot the answer:  --input y
```

**What it means:** the command read from the terminal and waited for an answer,
and nobody can type one in cron or CI. whynot sees this only when the recording
was made in a terminal.

**What to try next:** use the command's own option for not asking, such as
`--yes`, `-y` or `--non-interactive`. If there is none, give the answer with
`--input y` so whynot can keep looking for other causes.

## Not explained within the limit of runs

```
mkdir bin
printf '#!/bin/sh\nexit 0\n' > bin/mytool
chmod +x bin/mytool
printf '#!/bin/sh\nmytool\n' > job.sh
chmod +x job.sh
PATH="$PWD/bin:$PATH" whynot cron --yes --max-runs 3 -- ./job.sh
```

```
Not explained within 3 runs. Try a higher --max-runs.
```

**What it means:** whynot is allowed a number of test runs, set by `--max-runs`
(100 by default). It reached that number before it could prove a cause. The
example gives it only 3 runs.

**What to try next:** raise `--max-runs`, as in `--max-runs 200`, and run the
same command again.

## Nothing whynot can test is different

```
printf '#!/bin/sh\n[ -f ready ] || exit 1\n' > job.sh
chmod +x job.sh
touch ready
whynot record -o good.json -- ./job.sh
rm ready
whynot record -o bad.json -- ./job.sh
whynot explain --yes good.json bad.json
```

```
Nothing whynot can test is different between the two runs.
```

**What it means:** the two recordings match in everything whynot compares:
variables, PATH and its order, the starting folder, the shell, the time zone,
the terminal, umask and the open-file limit. Whatever made the difference is
outside that list. In the example, the `ready` file existed for the first run
and not for the second; files are not compared.

**What to try next:** compare the two runs yourself for what whynot does not
test: files, the network, the time, program versions. If whynot printed
`Differences whynot cannot test here`, those settings differ but it could not
try them on this machine.

## A clue is not a cause

After some of these answers, whynot adds a line that starts `A clue, not
proven:` or a list under `Not proven, but look at this:`. These come from the
error text or from a quick look at the machine. whynot did not test them, so
check them yourself before you rely on them.
