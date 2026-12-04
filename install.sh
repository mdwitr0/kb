#!/usr/bin/env bash
set -euo pipefail

REPO="mdwitr0/kb"
BIN_DIR="${KB_BIN_DIR:-$HOME/.local/bin}"

# 1. If executed from a local git checkout with Go installed, build from source
if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "$(dirname "${BASH_SOURCE[0]}")/cmd/kb/main.go" ] && command -v go >/dev/null 2>&1; then
  SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  mkdir -p "$SRC/bin"
  (cd "$SRC" && go build -o "$SRC/bin/kb" ./cmd/kb)
  exec "$SRC/bin/kb" setup "$@"
fi

# 2. Otherwise download prebuilt GitHub Release binary
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  linux|darwin) ;;
  *)
    echo "Unsupported OS: $OS (use 'go install github.com/$REPO/cmd/kb@latest' on Windows/BSD)" >&2
    exit 1
    ;;
esac

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $ARCH (use 'go install github.com/$REPO/cmd/kb@latest')" >&2
    exit 1
    ;;
esac

TAG="${KB_VERSION:-}"
if [ -z "$TAG" ]; then
  TAG="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1 || true)"
fi
if [ -z "$TAG" ]; then
  echo "Failed to resolve latest release tag from github.com/$REPO" >&2
  exit 1
fi

VER="${TAG#v}"
ARCHIVE="kb_${VER}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/$REPO/releases/download/$TAG"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "Downloading kb $TAG ($OS/$ARCH)..."
curl -fsSL "$BASE_URL/$ARCHIVE" -o "$TMP/$ARCHIVE"
curl -fsSL "$BASE_URL/checksums.txt" -o "$TMP/checksums.txt"

EXPECTED="$(awk -v f="$ARCHIVE" '$2 == f {print $1}' "$TMP/checksums.txt")"
if [ -z "$EXPECTED" ]; then
  echo "Checksum entry for $ARCHIVE not found in checksums.txt" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "$TMP/$ARCHIVE" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "$TMP/$ARCHIVE" | awk '{print $1}')"
else
  echo "Warning: neither sha256sum nor shasum found; skipping checksum verification" >&2
  ACTUAL="$EXPECTED"
fi

if [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "Checksum mismatch for $ARCHIVE: expected $EXPECTED, got $ACTUAL" >&2
  exit 1
fi

tar -xzf "$TMP/$ARCHIVE" -C "$TMP"
mkdir -p "$BIN_DIR"
install -m 0755 "$TMP/kb" "$BIN_DIR/kb"

# When piped via 'curl ... | bash', reconnect stdin to /dev/tty if interactive
if [ ! -t 0 ] && [ -r /dev/tty ]; then
  exec "$BIN_DIR/kb" setup "$@" </dev/tty
fi
exec "$BIN_DIR/kb" setup "$@"
