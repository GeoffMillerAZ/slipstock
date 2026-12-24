#!/usr/bin/env bash
# Fails when a Go file is not formatted. Files under testdata are left alone, because some are meant to be wrong.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

files=()
while IFS= read -r -d '' file; do
  if [ -f "$file" ]; then files+=("$file"); fi
done < <(git ls-files -z --cached --others --exclude-standard -- '*.go' ':(exclude,glob)**/testdata/**')
[ "${#files[@]}" -gt 0 ] || exit 0

unformatted=$("$(go env GOROOT)/bin/gofmt" -l "${files[@]}")
if [ -n "$unformatted" ]; then
  printf 'Run "go fmt ./..." to format these files:\n%s\n' "$unformatted" >&2
  exit 1
fi
