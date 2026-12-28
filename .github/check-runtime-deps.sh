#!/usr/bin/env bash
set -euo pipefail

# The pull_request checkout is the merge commit, with BASE as its first parent.
if git diff --quiet "$BASE" HEAD -- go.mod; then
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git show "${BASE}:go.mod" > "$tmp/base.mod"
go mod edit -json "$tmp/base.mod" | jq -r '.Require[]? | .Path + "@" + .Version' |
  LC_ALL=C sort -u > "$tmp/base"
# Only modules used to build the binary count, including transitive dependencies.
go list -mod=readonly -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}{{end}}{{end}}' . |
  LC_ALL=C sort -u > "$tmp/runtime"
LC_ALL=C comm -13 "$tmp/base" "$tmp/runtime" > "$tmp/changed"
if [[ -s "$tmp/changed" ]]; then
  cat "$tmp/changed"
  release='^((fix|feat)(\([^)]+\))?!?|[a-z]+(\([^)]+\))?!): '
  if [[ ! "$TITLE" =~ $release ]]; then
    echo '::error::Runtime modules changed. Use fix(deps): for a patch or a feature/breaking title for a larger release. Squash with the PR title.'
    exit 1
  fi
fi
