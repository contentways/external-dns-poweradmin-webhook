#!/usr/bin/env bash
set -euo pipefail

cache=${SCHEMA_CACHE:?Set SCHEMA_CACHE to a writable directory}
mkdir -p "$cache"
log=$(mktemp)
trap 'rm -f "$log"' EXIT

for manifest in "$@"; do
  for attempt in 1 2 3; do
    if kubeconform -strict -summary -cache "$cache" \
      -schema-location default \
      -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json' \
      "$manifest" >"$log" 2>&1; then
      cat "$log"
      break
    fi
    cat "$log" >&2
    if (( attempt == 3 )) || ! grep -q 'failed downloading schema' "$log" ||
      ! grep -q 'Invalid: 0,' "$log"; then
      exit 1
    fi
    echo "Schema download failed, retrying $manifest" >&2
    sleep $((attempt * 5))
  done
done
