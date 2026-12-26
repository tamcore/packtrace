#!/usr/bin/env bash
set -euo pipefail

# Include the full license set, including transitive notices from modernc.
go mod download
go list -m -f '{{if not .Main}}{{.Path}}@{{.Version}} {{.Dir}}{{end}}' $(awk '$2 ~ /^v[0-9]/ {print $1}' go.mod) |
while read -r module dir; do
  test -n "$dir" && compgen -G "$dir/LICENSE*" >/dev/null || exit 1
  for f in "$dir"/LICENSE*; do
    printf '\n%s / %s\n\n' "$module" "$(basename "$f")"
    cat "$f"
  done
done > DEPENDENCY_LICENSES.txt
test -s DEPENDENCY_LICENSES.txt
