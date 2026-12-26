#!/usr/bin/env bash
# Runs the command given to the GitHub Action once, as a run step would. Only if
# it fails, downloads whynot and adds a report to the job's summary. Nothing
# here may change the command's exit code. Written for bash 3.2, which Macs have.
set -u

run=${WHYNOT_RUN-}
setup=${WHYNOT_SETUP-}
workdir=${WHYNOT_WORKDIR-}
version=${WHYNOT_VERSION-}
whynot=${WHYNOT_PATH-}
unset WHYNOT_RUN WHYNOT_SETUP WHYNOT_WORKDIR WHYNOT_VERSION WHYNOT_PATH

if [ -z "${run//[[:space:]]/}" ]; then
  echo "::error::whynot: the run input is empty."
  exit 2
fi
case $setup in
  '' | /*) ;;
  *) setup=${GITHUB_WORKSPACE:-$PWD}/$setup ;;
esac
case $workdir in
  '' | /*) ;;
  *) workdir=./$workdir ;; # so that "-" is a folder, and CDPATH does not count
esac
if [ -n "$workdir" ] && ! cd "$workdir"; then
  echo "::error::whynot: cannot go to the working-directory."
  exit 1
fi

# If there is nowhere to work, just run the command.
if ! tmp=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/whynot.XXXXXX") ||
  ! printf '%s\n' "$run" >"$tmp/run.sh"; then
  exec bash -e -c "$run"
fi
trap 'rm -rf "$tmp"' EXIT

# Keep a copy of the output for the report, while still showing it live.
out=/dev/stdout
copier=
if mkfifo "$tmp/pipe"; then
  tee "$tmp/output" <"$tmp/pipe" &
  copier=$!
  out=$tmp/pipe
fi

# Cancelling a job signals only this script, so pass the signal on. Job control
# is on for one line because without it a background command ignores Ctrl-C.
cancelled=
set -m
if [ -n "$copier" ]; then
  bash -e "$tmp/run.sh" <&0 >"$out" 2>&1 &
else
  bash -e "$tmp/run.sh" <&0 &
fi
child=$!
set +m
trap 'cancelled=1; kill -INT "$child" 2>/dev/null' INT
trap 'cancelled=1; kill -TERM "$child" 2>/dev/null' TERM
while :; do
  wait "$child"
  code=$?
  kill -0 "$child" 2>/dev/null || break
done
trap - INT TERM

# Let the copy finish. A program the command left running can hold the pipe
# open for as long as it likes, so do not wait for that.
if [ -n "$copier" ]; then
  # Go by the clock: on a busy Mac, each sleep can take far longer than it says.
  give_up=$((SECONDS + 3))
  while kill -0 "$copier" 2>/dev/null && [ "$SECONDS" -lt "$give_up" ]; do
    sleep 0.05
  done
fi

if [ "$code" = 0 ] || [ -n "$cancelled" ]; then
  exit "$code"
fi

# Workflow commands only work at the start of a line.
if [ -n "$(tail -c 1 "$tmp/output" 2>/dev/null)" ]; then echo; fi

# Downloads the release and checks it against that release's checksums.txt.
download() {
  local os arch name url want got
  [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || {
    echo "whynot: the version input must look like v1.2.3"
    return 1
  }
  case ${RUNNER_OS-} in Linux) os=linux ;; macOS) os=darwin ;; *) return 1 ;; esac
  case ${RUNNER_ARCH-} in X64) arch=amd64 ;; ARM64) arch=arm64 ;; *) return 1 ;; esac
  name=whynot-$os-$arch
  url=https://github.com/thecodeworm/whynot/releases/download/$version
  for f in "$name" checksums.txt; do
    curl --proto '=https' --tlsv1.2 -fsSL --retry 2 --connect-timeout 10 --max-time 60 \
      -o "$tmp/$f" "$url/$f" || return 1
  done
  want=$(awk -v f="$name" '$2 == f { print $1 }' "$tmp/checksums.txt")
  if command -v sha256sum >/dev/null; then
    got=$(sha256sum <"$tmp/$name")
  else
    got=$(shasum -a 256 <"$tmp/$name")
  fi
  if [ -z "$want" ] || [ "${got%% *}" != "$want" ]; then
    echo "whynot: the download does not match its checksum, so it was not run."
    return 1
  fi
  chmod +x "$tmp/$name" && whynot=$tmp/$name
}

# Says why there is no report, in the log and on the summary page.
no_report() {
  echo "::warning::whynot: $1"
  printf '## whynot: the command failed (exit %s)\n\nNo report: %s\n\n' "$code" "$1" >>"$GITHUB_STEP_SUMMARY"
}

report() {
  [ -n "${GITHUB_STEP_SUMMARY-}" ] || return 0
  if [ -z "$whynot" ] && ! download; then
    no_report "could not download and check whynot."
    return
  fi
  [ -f "$tmp/output" ] || : >"$tmp/output"
  if ! "$whynot" summary --exit "$code" --setup "$setup" "$tmp/output" >"$tmp/report.md"; then
    no_report "this whynot program could not write one."
    return
  fi
  cat "$tmp/report.md" >>"$GITHUB_STEP_SUMMARY" &&
    echo "whynot: the report is on the job's summary page."
}

(report) || true
exit "$code"
