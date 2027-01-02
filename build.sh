#!/bin/sh
# Builds and tests with Docker, so you do not need Go installed.
# Usage: ./build.sh          build for Mac and Linux into dist/
#        ./build.sh test     run the tests on Linux, and on this Mac if it is one
set -eu
cd "$(dirname "$0")"
mkdir -p dist .cache
run() {
  docker run --rm -v "$PWD:/src" -v "$PWD/.cache:/cache" -w /src \
    -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e CGO_ENABLED=0 -e VERSION golang:1.26 sh -c "$1"
}
# The $ in single quotes is for the shell inside Docker, not this one.
# shellcheck disable=SC2016
linux_tests() { run 'test -z "$(gofmt -l *.go | tee /dev/stderr)" && go vet . && go test -count=1 -v .'; }
mac_tests() {
  case $(uname -m) in arm64) arch=arm64 ;; *) arch=amd64 ;; esac
  run "GOOS=darwin GOARCH=$arch go test -c -o dist/tests-darwin ." && ./dist/tests-darwin -test.v
}
if [ "${1:-}" != test ]; then
  # As above: the shell inside Docker expands these.
  # shellcheck disable=SC2016
  run 'set -e; for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
    GOOS=${t%/*} GOARCH=${t#*/} go build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=${VERSION:-dev}" -o "dist/whynot-${t%/*}-${t#*/}" .; done'
  ls dist
  exit
fi
run 'go mod download' # first, because the two runs below share one cache and would clash
linux_tests > .cache/linux.log 2>&1 & linux=$!
mac=
if [ "$(uname)" = Darwin ]; then mac_tests > .cache/mac.log 2>&1 & mac=$!; fi
bad=0
wait $linux || bad=1
if [ -n "$mac" ]; then wait $mac || bad=1; fi
for os in linux ${mac:+mac}; do
  echo "== $os"
  grep -E '^ *--- |^(FAIL|PASS|ok|panic)' ".cache/$os.log" || cat ".cache/$os.log"
done
[ $bad = 0 ] && echo "All tests passed." || echo "Something failed. Full logs: .cache/*.log"
exit $bad
