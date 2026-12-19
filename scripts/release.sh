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
# Any change or stray file would make the version "+dirty".
[[ -z "$(git status --porcelain)" ]] || die "uncommitted changes or stray files"

git fetch --quiet origin
[[ "$(git rev-parse HEAD)" == "$(git rev-parse origin/main)" ]] || die "main isn't pushed, or is behind"

commit="$(git rev-parse HEAD)"
ci="$(gh run list --commit "$commit" --workflow CI --json conclusion --jq '.[0].conclusion')"
[[ "$ci" == success ]] || die "CI for this commit is '${ci:-not run}', not success"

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
	ext=""
	[[ "$os" == windows ]] && ext=.exe
	cp "$f" "$out/crayonkat-$os-$arch$ext"
done

# The program for this laptop has to say exactly the tag. Anything else, like
# a "+dirty" or a commit-based version, would never see an update.
native="$out/crayonkat-$(go env GOOS)-$(go env GOARCH)"
[[ "$(go env GOOS)" == windows ]] && native="$native.exe"
got="$("$native" -version)"
[[ "$got" == "CrayonKat $tag" ]] || die "built program says '$got'"

go run ./cmd/makelist -version "$tag" -o dist/release.json "$out"/crayonkat-*
ssh-keygen -Y sign -f "$key" -n crayonkat-release dist/release.json

# Check it the way ssh-keygen would, with the public key.
allowed="$(mktemp)"
echo "crayonkat $(cat "$key.pub")" >"$allowed"
ssh-keygen -Y verify -f "$allowed" -I crayonkat -n crayonkat-release -s dist/release.json.sig <dist/release.json
rm "$allowed"

gh release upload "$tag" dist/release.json dist/release.json.sig --clobber

echo
echo "Draft $tag is ready: $(gh release view "$tag" --json url --jq .url)"
read -r -p "Publish it? [y/N] " answer
[[ "$answer" == y ]] || { echo "Left as a draft."; exit 0; }
gh release edit "$tag" --draft=false
echo "Published $tag."
