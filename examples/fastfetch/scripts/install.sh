#!/usr/bin/env bash
# Installs the latest Fastfetch for the current user, without sudo.
set -euo pipefail

case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=aarch64 ;;
  *) echo "no build for $(uname -m)"; exit 1 ;;
esac
name=fastfetch-linux-$arch
url=https://github.com/fastfetch-cli/fastfetch/releases/latest/download/$name.tar.gz

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $name"
curl -fL --progress-bar -o "$tmp/fastfetch.tar.gz" "$url"
tar -xzf "$tmp/fastfetch.tar.gz" -C "$tmp"
install -Dm755 "$tmp/$name/usr/bin/fastfetch" ~/.local/bin/fastfetch
echo "Installed in ~/.local/bin/fastfetch"
