#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BIN_DIR="$SCRIPT_DIR/src-tauri/binaries"
mkdir -p "$BIN_DIR"

TARGET_TRIPLE="$(rustc -vV | awk '/^host:/ { print $2 }')"
EXT=""
if [[ "$TARGET_TRIPLE" == *windows* ]]; then
  EXT=".exe"
fi

echo "Building Go sidecars for $TARGET_TRIPLE..."
(cd "$ROOT_DIR/server" && go build -ldflags="-s -w" -o "$BIN_DIR/vaultguard-server-${TARGET_TRIPLE}${EXT}" ./cmd/api)
(cd "$ROOT_DIR/agent" && go build -ldflags="-s -w" -o "$BIN_DIR/vaultguard-agent-${TARGET_TRIPLE}${EXT}" ./cmd/agent)
echo "Sidecars ready in $BIN_DIR"
