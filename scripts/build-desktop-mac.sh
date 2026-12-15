#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.1.0}"
ASSET_VERSION="${ASSET_VERSION:-$VERSION}"
ARCH="${ARCH:-$(uname -m)}"
if [[ "$ARCH" == "x86_64" ]]; then
  GOARCH="amd64"
elif [[ "$ARCH" == "arm64" ]]; then
  GOARCH="arm64"
else
  GOARCH="$ARCH"
fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN_DIR="$ROOT/bin"
APP_DIR="$BIN_DIR/AgyHub.app"
DMG_PATH="$BIN_DIR/AgyHub-${ASSET_VERSION}-darwin-${GOARCH}.dmg"

if [[ "${SKIP_WEB_BUILD:-0}" != "1" ]]; then
  echo "==> Building Web UI..."
  (cd "$ROOT/web" && npm run build)
fi

mkdir -p "$BIN_DIR"
rm -rf "$APP_DIR"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

echo "==> Building AgyHub macOS binary (${GOARCH}, CGO_ENABLED=1)..."
(
  cd "$ROOT"
  CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" \
    go build -ldflags "-s -w -X agyhub/internal/config.Version=${VERSION}" \
    -o "$APP_DIR/Contents/MacOS/AgyHub" ./cmd/agyhub-desktop
)

# Export PNG icon (fall back to host `go run` when cross-compiling amd64 on arm64 without Rosetta) and convert to .icns.
ICON_PNG="$(mktemp /tmp/agyhub-icon-XXXXXX.png)"
if ! "$APP_DIR/Contents/MacOS/AgyHub" --export-icon "$ICON_PNG" 2>/dev/null; then
  (cd "$ROOT" && go run ./cmd/agyhub-desktop --export-icon "$ICON_PNG")
fi
if command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
  ICONSET_DIR="$(mktemp -d /tmp/agyhub-iconset-XXXXXX.iconset)"
  sips -z 16 16     "$ICON_PNG" --out "$ICONSET_DIR/icon_16x16.png" >/dev/null
  sips -z 32 32     "$ICON_PNG" --out "$ICONSET_DIR/icon_16x16@2x.png" >/dev/null
  sips -z 32 32     "$ICON_PNG" --out "$ICONSET_DIR/icon_32x32.png" >/dev/null
  sips -z 64 64     "$ICON_PNG" --out "$ICONSET_DIR/icon_32x32@2x.png" >/dev/null
  sips -z 128 128   "$ICON_PNG" --out "$ICONSET_DIR/icon_128x128.png" >/dev/null
  iconutil -c icns "$ICONSET_DIR" -o "$APP_DIR/Contents/Resources/AgyHub.icns"
  rm -rf "$ICONSET_DIR"
else
  cp "$ICON_PNG" "$APP_DIR/Contents/Resources/AgyHub.png"
fi
rm -f "$ICON_PNG"

cat > "$APP_DIR/Contents/PkgInfo" <<'EOF'
APPL????
EOF

cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleExecutable</key>
  <string>AgyHub</string>
  <key>CFBundleIdentifier</key>
  <string>io.agyhub.desktop</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>AgyHub</string>
  <key>CFBundleDisplayName</key>
  <string>AgyHub</string>
  <key>CFBundleIconFile</key>
  <string>AgyHub</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
EOF

if command -v hdiutil >/dev/null 2>&1; then
  echo "==> Creating DMG installer at $DMG_PATH..."
  rm -f "$DMG_PATH"
  STAGING_DIR="$(mktemp -d /tmp/agyhub-dmg-XXXXXX)"
  cp -R "$APP_DIR" "$STAGING_DIR/AgyHub.app"
  ln -s /Applications "$STAGING_DIR/Applications"
  hdiutil create -volname "AgyHub" -srcfolder "$STAGING_DIR" -ov -format UDZO "$DMG_PATH"
  rm -rf "$STAGING_DIR"
fi

echo "==> Done! macOS bundle: $APP_DIR"
