#!/bin/sh
# Installs Didban from a GitHub release and runs `didban install` with your arguments.
#
#   curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh | sudo sh -s -- hub --hub-ip 192.168.51.33 --db risdb=10.0.200.42
#   curl -fsSL https://raw.githubusercontent.com/erfuun/didban/main/install.sh | sudo sh -s -- agent --bundle /root/agent-risdb.tar.gz
#
# DIDBAN_VERSION=0.1.0 pins a version (default: the latest release).
set -eu

REPO="erfuun/didban"
BIN="/usr/local/bin/didban"

fail() { echo "install.sh: $*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || fail "run it as root (use sudo sh)"
[ "$(uname -s)" = "Linux" ] || fail "Linux only"
[ "$#" -gt 0 ] || fail "usage: install.sh hub|agent [flags]  (see docs/operations/install.md)"

case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) fail "unsupported CPU $(uname -m)" ;;
esac

fetch() { # url output
  if command -v curl >/dev/null 2>&1; then curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then wget -q "$1" -O "$2"
  else fail "curl or wget is required"; fi
}

version="${DIDBAN_VERSION:-}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
if [ -z "$version" ]; then
  fetch "https://api.github.com/repos/$REPO/releases/latest" "$tmp/latest.json"
  version="$(sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)"
  [ -n "$version" ] || fail "could not find the latest release"
fi
version="${version#v}"

name="didban_${version}_linux_${arch}"
base="https://github.com/$REPO/releases/download/v${version}"
echo "Downloading Didban ${version} (${arch})..."
fetch "$base/$name.tar.gz" "$tmp/$name.tar.gz"
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS"
(cd "$tmp" && grep " $name.tar.gz\$" SHA256SUMS | sha256sum -c - >/dev/null) || fail "checksum mismatch for $name.tar.gz"

tar -xzf "$tmp/$name.tar.gz" -C "$tmp" "$name/didban"
install -m 0755 "$tmp/$name/didban" "$BIN"
echo "Installed $BIN ($("$BIN" version))"

# When piped from curl, stdin is the script; give the installer the terminal
# so it can ask for the admin password.
if (: </dev/tty) 2>/dev/null; then exec "$BIN" install "$@" </dev/tty; fi
exec "$BIN" install "$@"
