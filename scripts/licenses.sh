#!/usr/bin/env bash
# Writes THIRD_PARTY_LICENSES.txt with the license of everything that ends up
# inside the program: the Go standard library and each module it uses.
set -euo pipefail
cd "$(dirname "$0")/.."

out=THIRD_PARTY_LICENSES.txt
[ -e "$out" ] || : > "$out" # the program embeds it, so it has to exist to list the modules
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

entry() { # name, files...
  printf '\n%s\n%s\n%s\n\n' "$(printf '=%.0s' {1..78})" "$1" "$(printf '=%.0s' {1..78})"
  shift
  for f in "$@"; do tr -d '\r' < "$f"; echo; done
}

{
  echo "Taskmer includes the following third-party software."
  entry "Go standard library and runtime ($(go env GOVERSION))" "$(go env GOROOT)/LICENSE"
  for arch in amd64 arm64; do
    GOOS=linux GOARCH=$arch go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/taskmer
  done | sort -u | while read -r path version dir; do
    files=()
    for f in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do
      if [ -f "$f" ]; then files+=("$f"); fi
    done
    if [ ${#files[@]} -eq 0 ]; then
      echo "no license found for $path" >&2
      exit 1
    fi
    entry "$path $version" "${files[@]}"
  done
} > "$tmp"
cp "$tmp" "$out"
echo "$out: $(grep -c '^======' "$out" | awk '{print $1 / 2}') entries"
