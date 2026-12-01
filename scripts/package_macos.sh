#!/bin/bash
set -euo pipefail

if [[ $# != 4 || ! "$3" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ || ! "$4" =~ ^(amd64|arm64)$ ]]; then
  echo "Usage: $0 <executable> <output-directory> <version> <amd64|arm64>" >&2
  exit 1
fi

binary="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
mkdir -p "$2"
output="$(cd "$2" && pwd)"
version="$3"
arch="$4"
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

app="$work/staging/BoltDB Viewer.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$work/icon.iconset"
install -m 755 "$binary" "$app/Contents/MacOS/boltdb_viewer"
cp "$root/README.md" "$root/LICENSE" "$app/Contents/Resources/"
for size in 16 32 128 256 512; do
  sips -z "$size" "$size" "$root/resources/icon.png" --out "$work/icon.iconset/icon_${size}x${size}.png" >/dev/null
  double=$((size * 2))
  sips -z "$double" "$double" "$root/resources/icon.png" --out "$work/icon.iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$work/icon.iconset" -o "$app/Contents/Resources/icon.icns"
cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>BoltDB Viewer</string>
  <key>CFBundleDisplayName</key><string>BoltDB Viewer</string>
  <key>CFBundleIdentifier</key><string>tech.zc310.boltdbviewer</string>
  <key>CFBundleExecutable</key><string>boltdb_viewer</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>NSHighResolutionCapable</key><true/>
</dict></plist>
EOF
plutil -lint "$app/Contents/Info.plist"
codesign --force --deep --sign - "$app"
codesign --verify --deep --strict "$app"
ln -s /Applications "$work/staging/Applications"
hdiutil create -quiet -volname "BoltDB Viewer" -srcfolder "$work/staging" \
  -format UDZO "$output/boltdb-viewer_${version}_darwin_${arch}.dmg"
