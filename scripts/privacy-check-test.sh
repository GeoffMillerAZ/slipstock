#!/usr/bin/env bash
# Shows that privacy-check.sh fails when it should and passes when it should.
# Every bad text is joined from two pieces, so that this file passes the check itself.
set -euo pipefail

check="$(cd "$(dirname "$0")" && pwd)/privacy-check.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# A Git hook sets these, and they would point the commands below at the real repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_PREFIX GIT_COMMON_DIR GIT_OBJECT_DIRECTORY
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=Someone GIT_AUTHOR_EMAIL=someone@example.com
export GIT_COMMITTER_NAME=Someone GIT_COMMITTER_EMAIL=someone@example.com
cd "$work"

failures=0
expect() { # expect STATUS DESCRIPTION ARGUMENT...
  local want=$1 what=$2 got=0
  shift 2
  "$check" "$@" >/dev/null 2>&1 || got=$?
  if [ "$got" -ne "$want" ]; then
    echo "privacy-check-test: $what: exit $got, want $want" >&2
    failures=$((failures + 1))
  fi
}

expect 2 "outside a repository"
git init -q .
expect 0 "an empty repository"

bad=(
  "/Users""/ada/code"
  "see file:///ho""me/ada/notes"
  "/Volumes""/disk/code"
  "C:\\""Users\\ada"
  "ada""@mail.example-company.com"
  "https://claude"".ai/code/session_123"
  "https://chatgpt"".com/share/123"
  "Claude-Session"": 123"
)
for text in "${bad[@]}"; do
  printf '%s\n' "$text" > note.txt
  expect 1 "a file with $text"
  expect 1 "a message with $text" --message note.txt
done

cat > note.txt <<'EOF'
/Users/you/code, /home/runner/work and https://example.com/home/page
someone@example.com, 1+someone@users.noreply.github.com and git@github.com:someone/toolkit.git
go install example.com/tool@v1.2.3-rc.one
EOF
expect 0 "a file with placeholders"

git add . && git commit -qm "docs: add a note"
expect 0 "a clean commit"
base=$(git rev-parse HEAD)

printf '%s\n' "/Users""/ada/code" > leak.txt
git add . && git commit -qm "docs: add a leak"
git rm -q leak.txt && git commit -qm "docs: remove the leak"
expect 1 "a leak that a later commit removed"
expect 1 "the same leak in a range" "$base..HEAD"
expect 0 "a range without the leak" "HEAD~1..HEAD"
expect 2 "a range that does not exist" "missing..HEAD"

git reset -q --hard "$base"
git commit -q --allow-empty -m "docs: change nothing" -m "Claude-Session"": 123"
expect 1 "a commit message with a session"

git reset -q --hard "$base"
git commit -q --allow-empty -m "docs: change nothing" -m "Signed-off-by: Ada <ada""@mail.example-company.com>"
expect 0 "a signed commit"

[ "$failures" -eq 0 ] || exit 1
