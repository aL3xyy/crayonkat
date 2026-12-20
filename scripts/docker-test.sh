#!/usr/bin/env bash
# Build the Docker image and try it the way compose.yaml runs it: the page
# answers, the history survives a new container, and a stop is clean.
# Uses its own project name and port, so a real CrayonKat isn't touched.
set -euo pipefail
cd "$(dirname "$0")/.."

dir="$(mktemp -d)"
# Git Bash: a path Docker understands, and no rewriting of paths like /data.
if command -v cygpath >/dev/null; then dir="$(cygpath -m "$dir")"; fi
export MSYS_NO_PATHCONV=1
cp compose.yaml "$dir/"
echo '[{"name": "itself", "target": "tcp://127.0.0.1:8080", "interval": "10s"}]' >"$dir/monitors.json"
# mktemp and umask can make it private, and the container runs as another user.
chmod 755 "$dir" && chmod 644 "$dir/monitors.json"
cat >"$dir/test.yaml" <<YAML
services:
  crayonkat:
    image: crayonkat-test
    ports: !override ["127.0.0.1:18081:8080"]
YAML
dc() { docker compose -p crayonkat-test -f "$dir/compose.yaml" -f "$dir/test.yaml" "$@"; }
cleanup() {
	local code=$?
	[ "$code" = 0 ] || dc logs --tail 30 || true
	dc down --volumes --timeout 1 >/dev/null 2>&1 || true
	rm -rf "$dir"
	exit "$code"
}
trap cleanup EXIT

wait_for() { # wait_for <what> <command...>
	local what="$1"
	shift
	for _ in $(seq 30); do
		if "$@" >/dev/null 2>&1; then echo "ok    $what"; return; fi
		sleep 1
	done
	echo "FAIL  $what" >&2
	return 1
}
page() { curl -fsS http://127.0.0.1:18081/; }
# No grep -q behind a pipe: it stops reading at the first match, and with
# pipefail the program that's still writing then counts as a failure.
shows() { page | grep "$1" >/dev/null; }
logged() { dc logs | grep "$1" >/dev/null; }
# When the checks on the page ran, one per line.
times() { page | grep -oE '[0-9]{2}:[0-9]{2}:[0-9]{2}' | sort -u; }

docker build -q -t crayonkat-test . >/dev/null
echo "ok    build: $(docker run --rm crayonkat-test -version)"

dc up -d --no-build 2>/dev/null
wait_for "the status page answers" shows itself
wait_for "a check ran" logged 'msg=check name=itself status=UP'
before="$(times)"

dc stop 2>/dev/null
code="$(docker inspect -f '{{.State.ExitCode}}' "$(dc ps -aq)")"
[ "$code" = 0 ] || { echo "FAIL  stop: exit code $code" >&2; exit 1; }
logged 'msg=stopped' || { echo "FAIL  stop: it was killed" >&2; exit 1; }
echo "ok    a clean stop"

# A new container with the old volume, like after an update.
dc rm -f >/dev/null 2>&1
docker run --rm -v crayonkat-test_data:/data -v "$dir":/backup:ro busybox sh -c \
	'test -s /data/crayonkat.db && test "$(stat -c %u /data/crayonkat.db)" != 0'
echo "ok    the history is in the volume and isn't root's"
dc up -d --no-build 2>/dev/null
# A time from before can only come out of the old history.
wait_for "a new container shows the old checks" shows "${before%%$'\n'*}"
