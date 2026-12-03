#!/bin/bash
# Builds todown from its sources into build/, one file per platform:
#   build/todown.dmg  macOS (Apple silicon): todown.app, one binary inside,
#                     to drag into Applications (an app is a folder, hence
#                     the disk image)
#   build/todown.exe  Windows app (64 bits), one binary
# Each binary is the app and, with arguments, the todown command line.
#
#   scripts/build.sh            build only
#   scripts/build.sh --install  build, then install the app in ~/Applications
#                               (rebuilt at launch when the sources change)
#                               and the todown command in ~/.local/bin
#   scripts/build.sh --release  build the exact version of VERSION (no -dev
#                               suffix, no source fingerprint: no rebuild at
#                               launch), the one scripts/release.sh publishes
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

INSTALL=0
RELEASE=0
for arg in "$@"; do
  case "$arg" in
    --install) INSTALL=1 ;;
    --release) RELEASE=1 ;;
    *) echo "✗ option inconnue : $arg" >&2; exit 1 ;;
  esac
done
if [[ $INSTALL == 1 && $RELEASE == 1 ]]; then
  echo "✗ --release et --install sont incompatibles : une version publiée ne s'installe pas depuis les sources" >&2
  exit 1
fi

# Tools: Go (gvm), Node (Homebrew), wails3 (go install). A launch from the
# app has a short PATH.
if [[ -d "$HOME/.gvm/gos/go1.26" ]]; then
  export GOROOT="$HOME/.gvm/gos/go1.26"
  export PATH="$GOROOT/bin:$PATH"
fi
export PATH="$HOME/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH"
for tool in go node npm wails3 git; do
  command -v "$tool" >/dev/null || { echo "✗ $tool introuvable" >&2; exit 1; }
done

step() { echo "→ $*"; }

VERSION="$(tr -d '[:space:]' < VERSION)"
[[ $RELEASE == 1 ]] || VERSION="$VERSION-dev.$(date +%s)"
OUT="$ROOT/build"
TMP="$ROOT/build/.tmp"
rm -rf "$TMP"
mkdir -p "$TMP"

# Interface: bindings only when the Go services changed (slow), then Vite.
step "interface"
(cd desktop/frontend && [[ -d node_modules ]] || npm ci --silent)
SUM="$(cat desktop/*.go desktop/go.sum | shasum | cut -d' ' -f1)"
mkdir -p desktop/.task
if [[ "$(cat desktop/.task/bindings.sum 2>/dev/null)" != "$SUM" ]]; then
  (cd desktop && wails3 generate bindings -clean=true -ts -i >/dev/null)
  echo "$SUM" > desktop/.task/bindings.sum
fi
(cd desktop/frontend && npm run build --silent >/dev/null)

# The fingerprint is taken once the generated files are up to date. A release
# has none: it never rebuilds itself at launch.
LDFLAGS="-w -s -X github.com/abroudoux/todown/internal/version.Version=$VERSION"
if [[ $RELEASE == 1 ]]; then
  step "version $VERSION (publiée)"
else
  FINGERPRINT="$(go run ./scripts/fingerprint)"
  LDFLAGS="$LDFLAGS -X github.com/abroudoux/todown/internal/version.Fingerprint=$FINGERPRINT"
  step "version $VERSION (sources $FINGERPRINT)"
fi

step "macOS"
SDK=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk
[[ -d "$SDK" ]] && export SDKROOT="$SDK"
APP="$TMP/todown.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
(cd desktop && CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0 \
  CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 \
  go build -tags production -trimpath -buildvcs=false -ldflags="$LDFLAGS" \
  -o "$APP/Contents/MacOS/todown" .)
cp desktop/build/darwin/Info.plist "$APP/Contents/Info.plist"
cp desktop/build/darwin/icons.icns "$APP/Contents/Resources/"
xattr -cr "$APP"
codesign --force --deep --sign - "$APP" 2>/dev/null

step "Windows"
SYSO="desktop/wails_windows_amd64.syso"
(cd desktop && wails3 generate syso -arch amd64 -icon build/windows/icon.ico \
  -manifest build/windows/wails.exe.manifest -info build/windows/info.json \
  -out wails_windows_amd64.syso >/dev/null)
(cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -tags production -trimpath -buildvcs=false -ldflags="$LDFLAGS -H windowsgui" \
  -o "$TMP/todown.exe" .)
rm -f "$SYSO"

# Replace the previous build only once everything is built.
step "image disque"
mkdir "$TMP/dmg"
ditto "$TMP/todown.app" "$TMP/dmg/todown.app"
ln -s /Applications "$TMP/dmg/Applications"
hdiutil create -quiet -volname todown -srcfolder "$TMP/dmg" -fs HFS+ -format UDZO -ov "$TMP/todown.dmg"
rm -rf "$OUT/todown.app" "$OUT/todown-mac.zip" "$OUT/todown.dmg" "$OUT/todown.exe"
mv "$TMP/todown.dmg" "$TMP/todown.exe" "$OUT/"
echo "✓ $OUT/todown.dmg"
echo "✓ $OUT/todown.exe"

if [[ $INSTALL == 1 ]]; then
  step "installation"
  DEST="$HOME/Applications/todown.app"
  mkdir -p "$HOME/Applications" "$HOME/.local/bin"
  rm -rf "$DEST.new"
  ditto "$TMP/todown.app" "$DEST.new"
  rm -rf "$DEST"
  mv "$DEST.new" "$DEST"
  ln -sfn "$DEST/Contents/MacOS/todown" "$HOME/.local/bin/todown"
  CONFIG="$HOME/Library/Application Support/todown"
  mkdir -p "$CONFIG"
  echo "$ROOT" > "$CONFIG/source-dir"
  echo "✓ $DEST (commande : ~/.local/bin/todown)"
fi
rm -rf "$TMP"
