#!/usr/bin/env bash
# Fails when this repository shows somebody's home folder, an email address or a link to an assistant session.
#
#   privacy-check.sh                 the files, and the content and messages of commits no remote has yet
#   privacy-check.sh BASE..HEAD      the files, and the content and messages of those commits
#   privacy-check.sh --message FILE  one commit message
#
# It knows shapes and no names, so it does not notice a private project that is mentioned by name.
# A test that needs such a text joins it from two pieces.
# Exit 0: nothing found. Exit 1: something found. Exit 2: the check could not run.
set -euo pipefail
export LC_ALL=C

home='(^|[^A-Za-z0-9_./-]|file://)(/Users|/home|/Volumes)/[A-Za-z0-9_.-]+|[A-Za-z]:\\+Users\\+[A-Za-z0-9_.-]+'
email='[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}'
session='claude\.ai/(code/session|chat/|share/)|(chatgpt\.com|chat\.openai\.com)/(c|share|codex)/|gemini\.google\.com/(app|share)/|Claude-Session[:]'
shapes="$home|$email|$session"

# Folders of people who do not exist, reserved domains, GitHub's noreply addresses, Git remotes and versions.
fine='[/\\](Users|home|Volumes)[/\\]+(user|username|me|you|name|example|someone|runner)\.?$'
fine="$fine"'|@([A-Za-z0-9-]+\.)*(example\.(com|org|net)|example|test|invalid|localhost)$'
fine="$fine"'|@users\.noreply\.github\.com$|(^|:)noreply@github\.com$|(^|:)git@[A-Za-z0-9.-]+$|@v[0-9]+\.[0-9][A-Za-z0-9.-]*$'

fail() { echo "privacy-check: $1" >&2; exit 2; }

# Runs a search that exits 1 when it finds nothing. Any higher exit means that it did not search.
search() {
  local status=0
  "$@" || status=$?
  [ "$status" -le 1 ] || fail "the search failed"
}

not_fine() { search grep -viE "$fine"; }

# A contributor may sign a commit, so the address in a line such as "Signed-off-by: Name <address>" is left out.
in_message() { sed -E 's/^([A-Za-z-]+-by: .*)<[^>]*>/\1/' | search grep -noE "$shapes" | not_fine; }

found=""
add() { if [ -n "$1" ]; then found="$found$1"$'\n'; fi; }

if [ "${1:-}" = "--message" ]; then
  [ -r "${2:-}" ] || fail "cannot read the message file"
  add "$(in_message < "$2")"
else
  root=$(git rev-parse --show-toplevel 2>/dev/null) || fail "this is not a Git repository"
  cd "$root"
  add "$(search git grep --untracked -nIoE -e "$shapes" | not_fine)"

  if [ -n "${1:-}" ]; then
    commits=$(git rev-list "$1") || fail "there is no commit range $1"
  elif git rev-parse -q --verify HEAD >/dev/null; then
    commits=$(git rev-list HEAD --not --remotes) || fail "cannot list the commits"
  else
    commits=""
  fi
  for commit in $commits; do
    short=${commit:0:12}
    add "$(search git grep -nIoE -e "$shapes" "$commit" | sed "s/^$commit/commit $short/" | not_fine)"
    message=$(git show -s --format=%B "$commit") || fail "cannot read commit $short"
    add "$(printf '%s\n' "$message" | in_message | sed "s/^/commit $short:message:/")"
  done
fi

if [ -n "$found" ]; then
  echo "This would become public. Remove it, also from the commits that are named:" >&2
  printf '%s' "$found" >&2
  exit 1
fi
