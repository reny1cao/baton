#!/bin/sh
# Prints the licenses of everything that is part of the program.
set -eu
cd "$(dirname "$0")"
{
  for p in linux darwin windows; do GOOS=$p go list -deps -f '{{with .Module}}{{.Path}} {{.Version}} {{.Dir}}{{end}}' .; done
  echo "go $(go env GOVERSION) $(go env GOROOT)"
} | sort -u | while read -r name version dir; do
  [ -n "$dir" ] || { dir=$version version=; }
  printf '==== %s %s\n\n' "$name" "$version"
  cat "$dir"/LICEN[SC]E* "$dir"/NOTICE* 2>/dev/null || true
  echo
done
printf '==== Lucide, the icons of the pages\n\n'
cat internal/server/site/lucide-license.txt
