#!/usr/bin/env bash
# Commands for the action are single-quoted on purpose, and some functions are
# only called through check.
# shellcheck disable=SC2016,SC2329
# Tests run.sh the way a runner uses it, with made-up GITHUB_* values.
# Usage: action/test.sh /path/to/whynot [--offline]
set -u

whynot=$1
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
case $(uname -s) in Darwin) os=macOS ;; *) os=Linux ;; esac
case $(uname -m) in arm64 | aarch64) arch=ARM64 ;; *) arch=X64 ;; esac
export RUNNER_OS=$os RUNNER_ARCH=$arch RUNNER_TEMP=$work GITHUB_WORKSPACE=$work
export GITHUB_STEP_SUMMARY=$work/summary.md
cd "$work" || exit 1
bad=0

# step RUN [VAR=value...] runs the action and leaves code, out and summary.
step() {
  local run=$1
  shift
  : >"$GITHUB_STEP_SUMMARY"
  env WHYNOT_PATH="$whynot" WHYNOT_VERSION=v0.3.0 "$@" WHYNOT_RUN="$run" bash "$here/run.sh" >out 2>&1
  code=$?
}
check() { # check NAME COMMAND...
  local name=$1
  shift
  if "$@"; then
    echo "ok   $name"
  else
    echo "FAIL $name (exit $code)"
    sed 's/^/     out: /' out
    sed 's/^/     summary: /' "$GITHUB_STEP_SUMMARY"
    bad=1
  fi
}
in_out() { grep -qF -- "$1" out; }
in_summary() { grep -qF -- "$1" "$GITHUB_STEP_SUMMARY"; }
empty_summary() { [ ! -s "$GITHUB_STEP_SUMMARY" ]; }

step 'echo hello; echo warn >&2'
check "a passing command passes" test "$code" = 0
check "its output is shown" in_out hello
check "its errors are shown" in_out warn
check "no report when it passes" empty_summary

step 'echo one >>count; exit 42'
check "the exit code is kept" test "$code" = 42
check "the command ran once" test "$(wc -l <count)" -eq 1
check "the report has the exit code" in_summary "(exit 42)"
check "the report says there is no clue" in_summary "found no clue"

step 'printf "last words"; exit 5' WHYNOT_PATH= RUNNER_OS=Other
check "a warning after half a line still works" grep -q '^::warning::' out

step $'false\necho not-reached'
check "bash -e stops at the first error" test "$code" = 1
check "nothing after the error ran" test "$(grep -c not-reached out)" = 0

step 'no-such-program-here'
check "a missing program keeps exit 127" test "$code" = 127
check "a missing program is a clue" in_summary "A clue, not proven:** \`no-such-program-here\`"

step 'printf "%s\n" "\`\`\`" "</details><img src=x>" "::error::boom"; exit 1'
check "backticks cannot end the block" in_summary '````text'
check "html stays inside the block" in_summary '</details><img src=x>'

env APP_REGION=eu "$whynot" env -o works.json 2>/dev/null
step 'set -u; echo "$APP_REGION"' WHYNOT_SETUP=works.json
check "an unset variable fails" test "$code" != 0
check "the setup file shows what differs" in_summary "<- named in the output"

mkdir -p sub
step 'basename "$PWD"; env | grep -c "^WHYNOT_" || true' WHYNOT_WORKDIR=sub
check "working-directory is used" in_out sub
check "the action's variables are not passed on" test "$(tail -n 1 out)" = 0

# A relative program is found from the workspace, like the setup file.
ln -s "$(cd "$(dirname "$whynot")" && pwd)/$(basename "$whynot")" program
for path in ./program "../${work##*/}/program"; do
  step 'exit 3' WHYNOT_PATH="$path" WHYNOT_WORKDIR=sub
  check "whynot-path $path works with working-directory" in_summary "found no clue"
done

# The names run.sh uses, or used, must stay what the user set them to.
names='run setup workdir version whynot tmp out copier cancelled child code give_up f program shellopts'
mine=()
for n in $names; do mine+=("$n=mine"); done
step "for n in $names; do echo \"\$n=\${!n}\"; done; env | grep '^_whynot_'; exit 3" "${mine[@]}"
check "the user's variables are not changed" test "$(grep -c '=mine$' out)" = "${#mine[@]}"
check "no variable is added" test "$(grep -c '^_whynot_' out)" = 0
env "${mine[@]}" "$whynot" env -o mine.json 2>/dev/null
step "echo $names; exit 3" "${mine[@]}" WHYNOT_SETUP=mine.json
check "nor are they in the report" test "$(grep -c 'named in the output' "$GITHUB_STEP_SUMMARY")" = 0
step 'echo "[$no_such_variable]"; set -o | grep monitor' SHELLOPTS=noglob
check "exported shell options are not changed" in_out "[]"
check "job control stays off" grep -q 'monitor.*off' out

for text in 'half a line' '<b>html</b>\n'; do
  step "printf '$text' >>\"\$GITHUB_STEP_SUMMARY\"; exit 3"
  check "the heading stands alone after: $text" test "$(grep -B 1 '^## whynot' "$GITHUB_STEP_SUMMARY" | head -n 1)" = ""
  check "the heading is there after: $text" grep -q '^## whynot' "$GITHUB_STEP_SUMMARY"
done
step 'printf "half a line" >>"$GITHUB_STEP_SUMMARY"; exit 3' WHYNOT_PATH= RUNNER_OS=Other
check "also when there is no report" grep -q '^## whynot' "$GITHUB_STEP_SUMMARY"

start=$SECONDS
step 'sleep 30 & echo started'
check "a program left running does not hold up the step" test $((SECONDS - start)) -lt 20

step 'exit 3' GITHUB_STEP_SUMMARY=/no/such/folder/summary.md
check "a summary that cannot be written keeps the exit code" test "$code" = 3

step 'exit 5' WHYNOT_PATH= WHYNOT_VERSION='v1.0.0/../x'
check "a strange version is refused" in_out "must look like"

if [ "${2:-}" != --offline ]; then
  step 'exit 5' WHYNOT_PATH= WHYNOT_VERSION=v0.0.999
  check "a failed download keeps the exit code" test "$code" = 5
  check "a failed download is reported" in_summary "could not download"

  # v0.2.0 is older than 'whynot summary', so this only tests the real download.
  step 'exit 6' WHYNOT_PATH= WHYNOT_VERSION=v0.2.0
  check "a release downloads and passes its checksum" in_summary "could not write one"
  check "and the exit code is still kept" test "$code" = 6
fi

# Cancelling a job sends a signal to the script alone.
: >"$GITHUB_STEP_SUMMARY"
for s in INT TERM; do
  rm -f ready
  # perl undoes the ignoring of Ctrl-C that "&" causes here but not on a runner.
  WHYNOT_PATH=$whynot WHYNOT_RUN="trap 'echo cleaned up; exit 9' $s; touch ready; for i in \$(seq 100); do sleep 0.1; done" \
    perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' bash "$here/run.sh" >out 2>&1 &
  pid=$!
  for _ in $(seq 100); do [ -f ready ] && break; sleep 0.1; done
  kill -"$s" "$pid"
  wait "$pid"
  code=$?
  check "$s reaches the command" test "$code" = 9
  check "$s lets it clean up" in_out "cleaned up"
done

exit $bad
