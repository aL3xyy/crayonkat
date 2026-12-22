#!/usr/bin/env bash
# Claude Code PreToolUse hook for Bash. Exit 2 blocks the command and shows Claude the reason.
#
# git commit: the stamps are checked by scripts/githooks/pre-commit, because only git knows which
#   folder a commit is made in. This makes sure that hook is on and isn't skipped.
# git push: refuses if a commit that isn't on GitHub yet holds a private file (lib.sh lists them).
#   scripts/githooks/pre-push checks the same thing for pushes made outside Claude Code.
set -uo pipefail

input="$(cat)"
has() { grep -Eq -- "$1" <<<"$input"; }
block() { echo "blocked: $*" >&2; exit 2; }

# git only counts where a command starts: first in the command string, or after && ; | (
# or a newline (\n in JSON). "git commit" inside a quoted message or description doesn't.
start='("command"[[:space:]]*:[[:space:]]*"|[;&|(]|\\n)[[:space:]]*'
end='([^a-z-]|$)'
count() { grep -oE -- "$1" <<<"$input" | wc -l; }
commit=0 push=0
# A commit made with "git -C <path to crayonkat-notes>" belongs to the notes repo and is left
# alone. Any other commit in the same command is still checked.
all="$(count "${start}git( +-[cC] +[^ ]+)* +commit$end")"
notes="$(count "${start}git +-C +[^ ]*crayonkat-notes[^ ]* +commit$end")"
[ "$all" -gt "$notes" ] && commit=1
# Pushes are always checked: looking at this repo's commits during a notes push costs nothing.
has "${start}git( +-[cC] +[^ ]+)* +push$end" && push=1
[ "$commit" = 1 ] || [ "$push" = 1 ] || exit 0

cd "${CLAUDE_PROJECT_DIR:-.}" || block "can't find the project folder"
. scripts/hooks/lib.sh
if [ "$commit" = 1 ]; then
	[ "$(git config core.hooksPath)" = scripts/githooks ] ||
		block "git's hooks are off. Turn them on: git config core.hooksPath scripts/githooks"
	has 'core\.hooksPath=' && block "don't skip the commit hook."
	# In a quoted message it's only text, so quoted parts and heredocs don't count.
	bare="$(sed -E 's/<<.*//; s/\\"[^"]*\\"//g; s/'"'[^']*'"'//g' <<<"$input")"
	grep -Eq -- 'commit[^;&|]* (--no-verify|-[a-zA-Z]*n[a-zA-Z]*)([^a-z-]|$)' <<<"$bare" && block "don't skip the commit hook."
fi

if [ "$push" = 1 ]; then
	for c in $(git rev-list HEAD --not --remotes); do
		bad="$(private_files "$c")"
		[ -z "$bad" ] || block "commit $(git rev-parse --short "$c") holds private files: $bad"
	done
fi
exit 0
