#!/bin/sh
# Installs the latest barista release into ~/.local/bin (override with BIN_DIR).
#   curl -fsSL https://raw.githubusercontent.com/timn-sh/barista/main/install.sh | sh
set -eu

REPO="timn-sh/barista"
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"

[ "$(uname -s)" = "Linux" ] || { echo "barista currently supports Linux only" >&2; exit 1; }
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

TAG="${BARISTA_VERSION:-$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')}"
[ -n "$TAG" ] || { echo "could not determine the latest release" >&2; exit 1; }
VERSION="${TAG#v}"
FILE="barista_${VERSION}_linux_${ARCH}.tar.gz"
URL="https://github.com/$REPO/releases/download/$TAG"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "☕ downloading barista $VERSION ($ARCH)…"
curl -fsSL -o "$TMP/$FILE" "$URL/$FILE"
curl -fsSL -o "$TMP/checksums.txt" "$URL/checksums.txt"
(cd "$TMP" && grep " $FILE\$" checksums.txt | sha256sum -c --quiet -) || { echo "checksum mismatch" >&2; exit 1; }

tar -xzf "$TMP/$FILE" -C "$TMP" barista
mkdir -p "$BIN_DIR"
install -m 755 "$TMP/barista" "$BIN_DIR/barista"
echo "✓ installed to $BIN_DIR/barista"

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "! $BIN_DIR is not on your PATH — add it to your shell rc" ;;
esac
echo "  next: run 'barista setup' once, then 'barista' to pick a JDK"
