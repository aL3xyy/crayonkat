#!/usr/bin/env bash
# Run every check CI runs, plus go vet for the other system and the tests without -race.
# A passing step prints one line, a failing one prints its whole output.
#
# On Windows run it from Git Bash. The race tests need a C compiler there (e.g. MinGW-w64).
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

failed=0

step() {
	local name="$1" out
	shift
	if out="$("$@" 2>&1)"; then
		echo "ok    $name"
		return
	fi
	failed=1
	printf 'FAIL  %s\n%s\n' "$name" "$out"
}

# gofmt -l only lists the files, it doesn't fail on them.
formatted() {
	local files
	files="$(gofmt -l .)" || return 1
	[ -z "$files" ] || { echo "$files"; return 1; }
}

step "gofmt" formatted
step "go vet (linux)" env GOOS=linux go vet ./...
step "go vet (windows)" env GOOS=windows go vet ./...
# Same version as .github/workflows/ci.yml.
step "staticcheck" go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
step "go test" go test ./...
step "go test -race" go test -race ./...

exit "$failed"
