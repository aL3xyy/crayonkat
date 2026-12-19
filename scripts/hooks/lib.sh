# Shared by check.sh, review-package.sh and the hooks. Source it, don't run it.
#
# The stamps live in .git/crayonkat/, so they never get committed and each clone has its own.
#   verified  tree hash of the working copy when scripts/check.sh last passed
#   reviewed  HEAD when scripts/review-package.sh last made a review package

stamp_dir() {
	local d
	d="$(git rev-parse --git-path crayonkat)" || return 1
	mkdir -p "$d" && echo "$d"
}

# Prints a tree hash for the whole working copy: tracked files with their edits, plus new
# files that aren't ignored. It stages into a throwaway index, so the real index is untouched.
# Same files, same hash, so a stamp stops matching the moment any file changes.
worktree_tree() {
	local idx tree
	idx="$(mktemp)" || return 1
	cp "$(git rev-parse --git-path index)" "$idx" 2>/dev/null || : >"$idx"
	if GIT_INDEX_FILE="$idx" git add -A 2>/dev/null; then
		tree="$(GIT_INDEX_FILE="$idx" git write-tree)"
	fi
	rm -f "$idx"
	[ -n "${tree:-}" ] && echo "$tree"
}

# Files that differ between HEAD and the working copy, one per line.
changed_files() {
	git diff --name-only HEAD "$(worktree_tree)"
}

# Files that must never reach the public repo. Prints the ones found in the given commit.
private_files() {
	git ls-tree -r --name-only "$1" | grep -E \
		-e '^CLAUDE\.md$' \
		-e '^docs/ROADMAP\.md$' \
		-e '(^|/)\.env$' -e '\.env$' \
		-e '(^|/)crayonkat-alerts\.json$' \
		-e '\.db(-wal|-shm)?$' \
		-e '(^|/)id_(ed25519|rsa|ecdsa)$' -e '\.(pem|key)$' \
		-e '(^|/)\.crayonkat-keys/'
}
