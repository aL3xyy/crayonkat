#!/usr/bin/env bash
# Make a release: scripts/release.sh v0.1.0
#
# Checks that main is clean, pushed and green in CI, tags it, lets GoReleaser
# build and upload a draft, signs release.json with the release key and only
# then publishes. Run it on the laptop with the key, from Git Bash on Windows.
# Needs goreleaser and gh (logged in). ssh-keygen asks for the key's password.
set -euo pipefail
cd "$(dirname "$0")/.."

tag="${1:?usage: scripts/release.sh v1.2.3}"
key="${CRAYONKAT_KEY:-$HOME/.crayonkat-keys/release}"

die() { echo "error: $*" >&2; exit 1; }

[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "$tag isn't a release like v1.2.3"
[[ -f "$key" ]] || die "no release key at $key"
[[ "$(git branch --show-current)" == main ]] || die "not on main"
# The update popup shows these points. Git on Windows can add a \r to each line.
grep -qxF "## $tag" <<<"$(tr -d '\r' <CHANGELOG.md)" || die "CHANGELOG.md says nothing about $tag"
# Any change or stray file would make the version "+dirty".
[[ -z "$(git status --porcelain)" ]] || die "uncommitted changes or stray files"

git fetch --quiet origin
[[ "$(git rev-parse HEAD)" == "$(git rev-parse origin/main)" ]] || die "main isn't pushed, or is behind"

commit="$(git rev-parse HEAD)"
ci="$(gh run list --commit "$commit" --workflow CI --json conclusion --jq '.[0].conclusion // "not run"')"
[[ "$ci" == success ]] || die "CI for this commit is '$ci', not success"

# Rerunning after a failure is fine, as long as the tag is on this commit.
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
	[[ "$(git rev-parse "$tag^{commit}")" == "$commit" ]] || die "$tag already exists on another commit"
else
	git tag -a "$tag" -m "$tag"
fi
git push --quiet origin "$tag"

GITHUB_TOKEN="$(gh auth token)" goreleaser release --clean

# GoReleaser keeps each program in its own folder as plain "crayonkat". Copy
# them out under the names they're uploaded with, which update.Make checks.
out=dist/upload
mkdir -p "$out"
for f in dist/crayonkat_*/crayonkat dist/crayonkat_*/crayonkat.exe; do
	[[ -f "$f" ]] || continue
	IFS=_ read -r _ os arch _ <<<"$(basename "$(dirname "$f")")"
	name="crayonkat-$os-$arch"
	[[ "$os" == windows ]] && name=CrayonKat.exe
	cp "$f" "$out/$name"
done
# Windows, macOS and Linux on x86-64 and ARM64, without Windows on ARM. If
# GoReleaser ever lays dist/ out differently, a list with systems missing
# would be signed.
count="$(ls "$out" | wc -l)"
[[ "$count" -eq 5 ]] || die "found $count programs in dist/, want 5"

# The program for this laptop has to say exactly the tag. Anything else, like
# a "+dirty" or a commit-based version, would never see an update.
native="$out/crayonkat-$(go env GOOS)-$(go env GOARCH)"
[[ "$(go env GOOS)" == windows ]] && native="$out/CrayonKat.exe"
got="$("$native" -version)"
[[ "$got" == "CrayonKat $tag" ]] || die "built program says '$got'"

go run ./cmd/makelist -version "$tag" -o dist/release.json "$out"/*
ssh-keygen -Y sign -f "$key" -n crayonkat-release dist/release.json

# Check it with the keys built into CrayonKat, not just the one on this
# laptop: a key the program doesn't know would pass ssh-keygen and still be
# ignored by every copy.
go run ./cmd/makelist -version "$tag" -check dist/release.json

# Only ever add the list to a draft. Rerun after publishing, and --clobber
# would swap files under people who already downloaded them.
draft="$(gh release view "$tag" --json isDraft --jq .isDraft)"
[[ "$draft" == true ]] || die "$tag is already published, not touching it"
gh release upload "$tag" dist/release.json dist/release.json.sig --clobber

# What GitHub serves has to be byte for byte what was signed.
back="$(mktemp -d)"
gh release download "$tag" --dir "$back" --pattern 'release.json*'
cmp dist/release.json "$back/release.json" && cmp dist/release.json.sig "$back/release.json.sig" ||
	die "the uploaded list isn't what was signed"
rm -r "$back"

echo
echo "Draft $tag is ready: $(gh release view "$tag" --json url --jq .url)"
read -r -p "Publish it? [y/N] " answer
[[ "$answer" == y ]] || { echo "Left as a draft."; exit 0; }
gh release edit "$tag" --draft=false
echo "Published $tag."
# v0.2.1 and older have another file name, so this link only works from now on.
if grep -q "releases/download/v0.2.1/" README.md; then
	echo "Now change both Windows links in README.md to releases/latest/download/CrayonKat.exe"
fi
