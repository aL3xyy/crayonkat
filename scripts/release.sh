#!/usr/bin/env bash
# Make a release: scripts/release.sh v0.1.0
#
# Checks that main is clean, pushed and green in CI, tags it, lets GoReleaser
# build and upload a draft, signs release.json with the release key and only
# then publishes. Run it on the laptop with the key, from Git Bash on Windows.
# Needs goreleaser, gh (logged in) and Inno Setup 6.3 or newer for the Windows
# setup. ssh-keygen asks for the key's password.
set -euo pipefail
cd "$(dirname "$0")/.."

tag="${1:?usage: scripts/release.sh v1.2.3}"
key="${CRAYONKAT_KEY:-$HOME/.crayonkat-keys/release}"

die() { echo "error: $*" >&2; exit 1; }

[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "$tag isn't a release like v1.2.3"
[[ -f "$key" ]] || die "no release key at $key"
# Inno Setup's compiler, for CrayonKat-Setup.exe. Found here before anything
# is tagged, so a missing one doesn't leave a half-made release.
iscc="${ISCC:-}"
if [[ -z "$iscc" ]]; then
	for try in "/c/Program Files (x86)/Inno Setup 6/ISCC.exe" "$LOCALAPPDATA/Programs/Inno Setup 6/ISCC.exe"; do
		[[ -f "$try" ]] && iscc="$try" && break
	done
fi
[[ -n "$iscc" && -f "$iscc" ]] || die "no Inno Setup 6 found, install it or set ISCC to its ISCC.exe"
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

# The setup wraps the very CrayonKat.exe that goes into the list. Git Bash
# turns arguments that start with / into paths, and ISCC's options do, so
# that's off for this one command. The paths are made full Windows paths
# instead: ISCC reads a relative one from the folder of the .iss.
setupDir=dist/setup
setup="$setupDir/CrayonKat-Setup.exe"
rm -rf "$setupDir"
mkdir -p "$setupDir"
MSYS2_ARG_CONV_EXCL='*' "$iscc" /Q "/DAppVersion=${tag#v}" "/DAppExe=$(cygpath -wa "$out/CrayonKat.exe")" \
	"/O$(cygpath -wa "$setupDir")" "$(cygpath -wa installer/crayonkat.iss)"
[[ -f "$setup" ]] || die "Inno Setup made no $setup"
# The version in the setup's file properties has to be the tag.
# The number fields, not the text: those are what VersionInfoVersion sets.
got="$(powershell -NoProfile -Command "\$v = (Get-Item '$(cygpath -wa "$setup")').VersionInfo; '{0}.{1}.{2}' -f \$v.FileMajorPart, \$v.FileMinorPart, \$v.FileBuildPart" | tr -d '\r')"
[[ "$got" == "${tag#v}" ]] || die "the setup says version '$got', want ${tag#v}"

go run ./cmd/makelist -version "$tag" -o dist/release.json "$out"/* "$setup"
ssh-keygen -Y sign -f "$key" -n crayonkat-release dist/release.json

# Check it with the keys built into CrayonKat, not just the one on this
# laptop: a key the program doesn't know would pass ssh-keygen and still be
# ignored by every copy.
go run ./cmd/makelist -version "$tag" -check dist/release.json

# Only ever add the list to a draft. Rerun after publishing, and --clobber
# would swap files under people who already downloaded them.
draft="$(gh release view "$tag" --json isDraft --jq .isDraft)"
[[ "$draft" == true ]] || die "$tag is already published, not touching it"
gh release upload "$tag" dist/release.json dist/release.json.sig "$setup" --clobber

# What GitHub serves has to be byte for byte what was signed.
back="$(mktemp -d)"
gh release download "$tag" --dir "$back" --pattern 'release.json*' --pattern CrayonKat-Setup.exe
cmp dist/release.json "$back/release.json" && cmp dist/release.json.sig "$back/release.json.sig" &&
	cmp "$setup" "$back/CrayonKat-Setup.exe" ||
	die "the uploaded list or setup isn't what was signed"
rm -r "$back"

echo
echo "Draft $tag is ready: $(gh release view "$tag" --json url --jq .url)"
read -r -p "Publish it? [y/N] " answer
[[ "$answer" == y ]] || { echo "Left as a draft."; exit 0; }
gh release edit "$tag" --draft=false
echo "Published $tag."
# Releases before the setup don't have it, so this link only works from now on.
if ! grep -q "releases/latest/download/CrayonKat-Setup.exe" README.md; then
	echo "Now change both Windows links in README.md to releases/latest/download/CrayonKat-Setup.exe"
fi
