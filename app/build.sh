#!/bin/zsh
# Builds todown.app and installs it in ~/Applications.
# Uses swiftc directly (no Xcode needed). Override the SDK with SDK=/path/to/MacOSX.sdk.
set -euo pipefail

cd "${0:A:h}"
APP_NAME="todown"
BUNDLE_ID="com.todown.app"
VERSION="1.0"
DEST="${DEST:-$HOME/Applications}"
BUILD="build"
APP="$BUILD/$APP_NAME.app"

# Pick a macOS SDK built by the installed compiler: a newer SDK than the
# compiler (e.g. after a Command Line Tools beta update) does not compile.
if [[ -z "${SDK:-}" ]]; then
  compiler=$(swiftc --version 2>&1 | sed -nE 's/.*swiftlang-([0-9]+\.[0-9]+).*/\1/p' | head -1)
  for sdk in /Library/Developer/CommandLineTools/SDKs/MacOSX[0-9]*.sdk(On) $(xcrun --show-sdk-path 2>/dev/null); do
    built=$(sed -nE 's/.*swift-compiler-version: .*swiftlang-([0-9]+\.[0-9]+).*/\1/p' \
      "$sdk/usr/lib/swift/Swift.swiftmodule/arm64e-apple-macos.swiftinterface" 2>/dev/null | head -1)
    if [[ -n "$built" && "$(printf '%s\n%s\n' "$built" "$compiler" | sort -V | tail -1)" == "$compiler" ]]; then
      SDK="$sdk"; break
    fi
  done
fi
echo "→ SDK: ${SDK:?aucun SDK compatible avec swiftc trouvé}"

FLAGS=(-O -swift-version 5 -target arm64-apple-macos14.0 -sdk "$SDK")
mkdir -p "$BUILD"

echo "→ compilation"
swiftc "${FLAGS[@]}" -parse-as-library Sources/Todown/*.swift -o "$BUILD/$APP_NAME"

echo "→ icône"
swiftc "${FLAGS[@]}" Icon/make-icon.swift -o "$BUILD/make-icon"
"$BUILD/make-icon" "$BUILD/icon-1024.png"
ICONSET="$BUILD/AppIcon.iconset"
rm -rf "$ICONSET" && mkdir -p "$ICONSET"
for s in 16 32 128 256 512; do
  sips -z $s $s "$BUILD/icon-1024.png" --out "$ICONSET/icon_${s}x${s}.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) "$BUILD/icon-1024.png" --out "$ICONSET/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$BUILD/AppIcon.icns"

echo "→ bundle"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BUILD/$APP_NAME" "$APP/Contents/MacOS/$APP_NAME"
cp "$BUILD/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"
cat > "$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>$APP_NAME</string>
	<key>CFBundleDisplayName</key><string>$APP_NAME</string>
	<key>CFBundleIdentifier</key><string>$BUNDLE_ID</string>
	<key>CFBundleExecutable</key><string>$APP_NAME</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$VERSION</string>
	<key>CFBundleVersion</key><string>$VERSION</string>
	<key>LSMinimumSystemVersion</key><string>14.0</string>
	<key>LSApplicationCategoryType</key><string>public.app-category.utilities</string>
	<key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
codesign --force --sign - "$APP"

echo "→ installation dans $DEST"
mkdir -p "$DEST"
rm -rf "$DEST/$APP_NAME.app"
cp -R "$APP" "$DEST/"
touch "$DEST/$APP_NAME.app"
echo "✓ $DEST/$APP_NAME.app"
