#!/usr/bin/env bash
set -euo pipefail

REPO="mdwitr0/kb"
BIN_DIR="${KB_BIN_DIR:-$HOME/.local/bin}"

run_setup() {
  local bin="$1"
  shift
  if [ ! -t 0 ] && [ -r /dev/tty ]; then
    exec "$bin" setup "$@" </dev/tty
  fi
  exec "$bin" setup "$@"
}

# 1. If executed from a local git checkout with Go installed, build from source
if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "$(dirname "${BASH_SOURCE[0]}")/cmd/kb/main.go" ] && command -v go >/dev/null 2>&1; then
  SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  mkdir -p "$SRC/bin"
  (cd "$SRC" && go build -o "$SRC/bin/kb" ./cmd/kb)
  run_setup "$SRC/bin/kb" "$@"
fi

# 2. Resolve target OS and architecture
RAW_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
OS=""
EXT="tar.gz"
BIN_NAME="kb"
case "$RAW_OS" in
  linux*)  OS="linux" ;;
  darwin*) OS="darwin" ;;
  mingw*|msys*|cygwin*)
    OS="windows"
    EXT="zip"
    BIN_NAME="kb.exe"
    ;;
esac

ARCH=""
case "$(uname -m)" in
  x86_64|amd64)  ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
esac

# Fallback to 'go install' on platforms without prebuilt archives (e.g. FreeBSD, Windows arm64)
if [ -z "$OS" ] || [ -z "$ARCH" ] || { [ "$OS" = "windows" ] && [ "$ARCH" != "amd64" ]; }; then
  if command -v go >/dev/null 2>&1; then
    echo "Installing kb from source via Go toolchain..."
    mkdir -p "$BIN_DIR"
    GOBIN="$BIN_DIR" go install "github.com/$REPO/cmd/kb@${KB_VERSION:-latest}"
    run_setup "$BIN_DIR/$BIN_NAME" "$@"
  fi
  echo "Unsupported platform ($RAW_OS/$(uname -m)) and 'go' is not installed." >&2
  exit 1
fi

# 3. Resolve latest release tag via redirect (avoids unauthenticated GitHub API rate limits)
TAG="${KB_VERSION:-}"
if [ -z "$TAG" ]; then
  EFFECTIVE_URL="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" || true)"
  case "$EFFECTIVE_URL" in
    */releases/tag/*) TAG="${EFFECTIVE_URL##*/releases/tag/}" ;;
  esac
fi
if [ -z "$TAG" ]; then
  TAG="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1 || true)"
fi
if [ -z "$TAG" ]; then
  echo "Failed to resolve latest release tag from github.com/$REPO" >&2
  exit 1
fi

VER="${TAG#v}"
ARCHIVE="kb_${VER}_${OS}_${ARCH}.${EXT}"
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

if [ "$EXT" = "zip" ]; then
  if command -v unzip >/dev/null 2>&1; then
    unzip -q "$TMP/$ARCHIVE" -d "$TMP"
  else
    python3 -c 'import sys, zipfile; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])' "$TMP/$ARCHIVE" "$TMP"
  fi
else
  tar -xzf "$TMP/$ARCHIVE" -C "$TMP"
fi

mkdir -p "$BIN_DIR"
install -m 0755 "$TMP/$BIN_NAME" "$BIN_DIR/$BIN_NAME"

run_setup "$BIN_DIR/$BIN_NAME" "$@"
