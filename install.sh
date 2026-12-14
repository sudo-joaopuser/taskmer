#!/usr/bin/env bash
# Installs Taskmer for the current user, without sudo:
#
#   curl -fsSL https://raw.githubusercontent.com/sudo-joaopuser/taskmer/main/install.sh | bash
#
# TASKMER_VERSION=v0.9.3       installs a given version instead of the latest
# TASKMER_INSTALL_DIR=/path    installs somewhere else than ~/.local/bin
set -euo pipefail

main() {
  local repo=sudo-joaopuser/taskmer
  local dir=${TASKMER_INSTALL_DIR:-$HOME/.local/bin}
  local version=${TASKMER_VERSION:-latest}
  local base=${TASKMER_BASE_URL:-https://github.com/$repo/releases}
  local arch url

  fail() { echo "taskmer: $*" >&2; exit 1; }

  [ "$(uname -s)" = Linux ] || fail "only Linux is supported (on Windows, use WSL)"
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "there is no build for $(uname -m), see https://github.com/$repo#build-from-source" ;;
  esac
  command -v sha256sum > /dev/null || fail "sha256sum was not found"

  if [ "$version" = latest ]; then url=$base/latest/download; else url=$base/download/$version; fi
  get() {
    if command -v curl > /dev/null; then
      curl -fsSL --retry 3 -o "$2" "$1"
    elif command -v wget > /dev/null; then
      wget -qO "$2" "$1"
    else
      fail "curl or wget is needed"
    fi
  }

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  local file=taskmer-linux-$arch
  echo "Downloading Taskmer ($version, $arch)..."
  get "$url/$file" "$tmp/$file" || fail "the download failed"
  get "$url/checksums.txt" "$tmp/checksums.txt" || fail "the download of the checksums failed"
  (cd "$tmp" && grep " $file\$" checksums.txt | sha256sum -c --status -) || fail "the checksum does not match, nothing was installed"

  mkdir -p "$dir"
  install -m 755 "$tmp/$file" "$dir/taskmer"
  echo "Installed $("$dir/taskmer" version) in $dir/taskmer"

  case ":$PATH:" in
    *":$dir:"*) echo "Start it with: taskmer" ;;
    *)
      echo
      echo "$dir is not in your PATH. Add it with:"
      echo "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.bashrc && source ~/.bashrc"
      ;;
  esac
  command -v vim > /dev/null || echo "The editor needs Vim: sudo apt install vim"
}

# Everything is in a function, so that a download cut in half runs nothing.
main "$@"
