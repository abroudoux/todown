#!/usr/bin/env bash
# Construit un ffmpeg/ffprobe minimal sous LGPL pour la plateforme courante
# et produit les archives attendues par internal/tools :
#   dist-tools/<outil>-7.1-<goos>-<goarch>.<tar.xz|zip>
# avec un seul binaire à la racine de l'archive. Affiche ensuite les SHA-256.
#
# macOS et Linux : bash natif. Windows : shell MSYS2 (MINGW64).
# Dépendances : un compilateur C, make, curl, tar, xz ; nasm sur x86_64 ;
# zip sur Windows. Variables facultatives : JOBS, OUT_DIR, WORK_DIR.
set -euo pipefail

FFMPEG_VERSION="7.1"
FFMPEG_URL="https://ffmpeg.org/releases/ffmpeg-${FFMPEG_VERSION}.tar.xz"
# Empreinte épinglée de l'archive officielle (ffmpeg.org ne publie qu'une
# signature GPG, pas de fichier SHA-256 : calculée à la première récupération).
FFMPEG_SHA256="40973d44970dbc83ef302b0609f2e74982be2d85916dd2ee7472d30678a7abe6"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="${OUT_DIR:-$ROOT/dist-tools}"
WORK_DIR="${WORK_DIR:-$ROOT/.build-ffmpeg}"

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'erreur : %s\n' "$*" >&2; exit 1; }

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

# --- plateforme (noms Go : goos/goarch) ---
case "$(uname -s)" in
  Darwin) GOOS=darwin ;;
  Linux) GOOS=linux ;;
  MINGW* | MSYS* | CYGWIN*) GOOS=windows ;;
  *) die "système non pris en charge : $(uname -s)" ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) GOARCH=arm64 ;;
  x86_64 | amd64) GOARCH=amd64 ;;
  *) die "architecture non prise en charge : $(uname -m)" ;;
esac
if [ "$GOOS/$GOARCH" = "windows/arm64" ]; then
  die "windows/arm64 n'est pas pris en charge"
fi
log "plateforme : $GOOS/$GOARCH"

EXE=""
ARCHIVE_EXT="tar.xz"
if [ "$GOOS" = "windows" ]; then
  EXE=".exe"
  ARCHIVE_EXT="zip"
fi

if [ "$GOARCH" = "amd64" ] && ! command -v nasm >/dev/null 2>&1; then
  die "nasm est requis pour construire ffmpeg sur x86_64"
fi
if [ "$GOOS" = "windows" ] && ! command -v zip >/dev/null 2>&1; then
  die "zip est requis sur Windows (pacman -S zip)"
fi
for cmd in curl tar xz make; do
  command -v "$cmd" >/dev/null 2>&1 || die "$cmd introuvable"
done

if [ -n "${JOBS:-}" ]; then
  :
elif command -v nproc >/dev/null 2>&1; then
  JOBS="$(nproc)"
else
  JOBS="$(sysctl -n hw.ncpu 2>/dev/null || echo 2)"
fi

# --- source : téléchargement vérifié, réutilisé s'il est déjà là ---
mkdir -p "$WORK_DIR" "$OUT_DIR"
TARBALL="$WORK_DIR/ffmpeg-${FFMPEG_VERSION}.tar.xz"
if [ ! -f "$TARBALL" ] || [ "$(sha256_of "$TARBALL")" != "$FFMPEG_SHA256" ]; then
  log "téléchargement de $FFMPEG_URL"
  rm -f "$TARBALL"
  curl -fsSL --retry 3 -o "$TARBALL" "$FFMPEG_URL"
fi
[ "$(sha256_of "$TARBALL")" = "$FFMPEG_SHA256" ] \
  || die "SHA-256 inattendu pour $(basename "$TARBALL")"

# --- configuration : LGPL, aucun GPL ni nonfree, aucune bibliothèque externe ---
SRC="$WORK_DIR/src"
BUILD="$WORK_DIR/build"
STAGE="$WORK_DIR/stage"
rm -rf "$SRC" "$BUILD" "$STAGE"
mkdir -p "$SRC" "$BUILD" "$STAGE"
tar -xJf "$TARBALL" -C "$SRC" --strip-components=1

CONFIGURE_ARGS=(
  --disable-everything
  --disable-autodetect
  --disable-doc
  --disable-debug
  --disable-network
  --disable-ffplay
  --enable-ffmpeg
  --enable-ffprobe
  --disable-shared
  --enable-static
  # Démuxeurs : mov couvre mov et mp4.
  --enable-demuxer=mov,matroska,avi,srt
  --enable-muxer=matroska
  # Décodeurs audio pour la synchro.
  --enable-decoder=aac,ac3,eac3,mp3,flac,opus,vorbis
  --enable-encoder=srt
  # Filtres demandés, plus ceux que ffmpeg insère lui-même dans un graphe audio.
  --enable-filter=aresample,pan,aformat,anull,abuffer,abuffersink
  # Nécessaires au fonctionnement (lecture de fichier, analyse des flux).
  --enable-protocol=file,pipe
  --enable-parser=aac,aac_latm,ac3,flac,mpegaudio,opus,vorbis
  --enable-bsf=aac_adtstoasc
)

if [ "$GOOS" = "windows" ]; then
  CONFIGURE_ARGS+=(--target-os=mingw32 --arch=x86_64)
fi
case "$GOOS" in
  linux | windows) CONFIGURE_ARGS+=(--extra-ldflags=-static) ;;
esac
# Garde-fou : ni GPL ni nonfree, quoi qu'il arrive plus haut.
for a in "${CONFIGURE_ARGS[@]}"; do
  case "$a" in --enable-gpl* | --enable-nonfree | --enable-version3) die "option interdite : $a" ;; esac
done

log "configure"
(cd "$BUILD" && "$SRC/configure" "${CONFIGURE_ARGS[@]}")
log "make -j$JOBS"
make -C "$BUILD" -j"$JOBS" ffmpeg ffprobe

# Vérifie que la licence est bien LGPL.
if "$BUILD/ffmpeg$EXE" -version | grep -qiE -- '--enable-(gpl|nonfree)'; then
  die "le binaire produit n'est pas LGPL"
fi

# --- archives : un outil par archive, binaire seul à la racine ---
for name in ffmpeg ffprobe; do
  bin="$name$EXE"
  strip "$BUILD/$bin" 2>/dev/null || log "strip ignoré pour $bin"
  rm -rf "${STAGE:?}"/*
  cp "$BUILD/$bin" "$STAGE/$bin"
  archive="$OUT_DIR/$name-${FFMPEG_VERSION}-$GOOS-$GOARCH.$ARCHIVE_EXT"
  rm -f "$archive"
  if [ "$ARCHIVE_EXT" = "zip" ]; then
    (cd "$STAGE" && zip -q -X "$archive" "$bin")
  else
    tar -C "$STAGE" -cJf "$archive" "$bin"
  fi
  log "archive : $archive"
done

# --- empreintes ---
log "SHA-256"
(
  cd "$OUT_DIR"
  for f in ffmpeg-"${FFMPEG_VERSION}"-"$GOOS"-"$GOARCH"."$ARCHIVE_EXT" \
    ffprobe-"${FFMPEG_VERSION}"-"$GOOS"-"$GOARCH"."$ARCHIVE_EXT"; do
    printf '%s  %s\n' "$(sha256_of "$f")" "$f"
  done
)
