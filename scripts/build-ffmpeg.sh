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

# --- test de fumée : rejoue ce que todown demande à ffmpeg/ffprobe ---
# Entrées synthétiques (lavfi, rawvideo, pcm) : aucun encodeur de production
# n'est nécessaire. Reprend les arguments de internal/media Remux.
smoke() {
  local ff="$1" fp="$2" d
  d="$(mktemp -d)"
  # EXIT (et non RETURN) : le nettoyage a aussi lieu quand die interrompt le script.
  SMOKE_DIR="$d"
  trap 'rm -rf "$SMOKE_DIR"' EXIT
  local q=(-hide_banner -loglevel error -y)
  log "test de fumée : $ff"

  cat >"$d/sub.srt" <<'SRT'
1
00:00:00,000 --> 00:00:00,800
Bonjour

2
00:00:01,000 --> 00:00:01,800
Au revoir
SRT

  # Entrées de test : conteneurs mkv, avi et mov (couvre mp4) avec vidéo + audio.
  # (mov n'accepte pas rawvideo yuv420p : entrée mov = audio seul, d'où `-map 0:v?`.)
  local sine=(-f lavfi -i "sine=frequency=440:sample_rate=48000:duration=2")
  local vid=(-f lavfi -i "color=c=blue:s=64x64:r=10:d=2")
  "$ff" "${q[@]}" "${vid[@]}" "${sine[@]}" -c:v rawvideo -c:a pcm_s16le -ac 2 -f matroska "$d/in.mkv" \
    || die "test de fumée : génération mkv échouée"
  "$ff" "${q[@]}" "${vid[@]}" "${sine[@]}" -c:v rawvideo -c:a pcm_s16le -ac 2 -f avi "$d/in.avi" \
    || die "test de fumée : génération avi échouée"
  "$ff" "${q[@]}" "${sine[@]}" -c:a pcm_s16le -ac 2 -f mov "$d/in.mov" \
    || die "test de fumée : génération mov échouée"

  local f
  for f in mkv avi mov; do
    # Remux comme internal/media.Remux : copie vidéo/audio, sous-titres en srt.
    "$ff" "${q[@]}" -i "$d/in.$f" -sub_charenc UTF-8 -i "$d/sub.srt" \
      -map '0:v?' -map 0:a -map 1:0 -c copy -c:s srt \
      -metadata:s:s:0 language=fre -metadata:s:s:0 title="Français" \
      -disposition:s:0 default "$d/out-$f.mkv" \
      || die "test de fumée : remux depuis $f échoué"
    local langs
    langs="$("$fp" -v error -select_streams s -show_entries stream_tags=language \
      -of default=nw=1:nk=1 "$d/out-$f.mkv")"
    [ "$langs" = "fre" ] || die "test de fumée : langue du sous-titre perdue ($f : '$langs')"

    # Audio mono 8 kHz s16le, entrée de la synchro de sous-titres.
    "$ff" "${q[@]}" -i "$d/in.$f" -vn -ac 1 -ar 8000 -f s16le "$d/a-$f.raw" \
      || die "test de fumée : décodage audio depuis $f échoué"
    # 2 s * 8000 Hz * 2 octets = 32000 ; tolérance de 10 %.
    local size
    size="$(wc -c <"$d/a-$f.raw" | tr -d ' ')"
    [ "$size" -ge 28800 ] && [ "$size" -le 35200 ] \
      || die "test de fumée : taille audio inattendue ($f : $size)"

    # Durée (nommage des dossiers).
    local dur
    dur="$("$fp" -v error -show_entries format=duration -of default=nw=1:nk=1 "$d/in.$f")"
    case "$dur" in 2.* | 1.9*) ;; *) die "test de fumée : durée inattendue ($f : '$dur')" ;; esac
  done
  log "test de fumée réussi"
}

if [ "${1:-}" = "--smoke-only" ]; then
  [ $# -eq 3 ] || die "usage : $0 --smoke-only <ffmpeg> <ffprobe>"
  smoke "$2" "$3"
  exit 0
fi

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
  # iconv : requis par -sub_charenc (internal/media Remux). libiconv système sur
  # macOS, glibc sur Linux, libiconv MSYS2 (statique) sur Windows.
  --enable-iconv
  --disable-ffplay
  --enable-ffmpeg
  --enable-ffprobe
  --disable-shared
  --enable-static
  # Démuxeurs : mov couvre mov et mp4.
  --enable-demuxer=mov,matroska,avi,srt
  --enable-muxer=matroska
  # Utilisés uniquement par le test de fumée (entrées synthétiques) et le
  # décodage audio brut de la synchro : muxers avi/mov/s16le, lavfi, pcm, rawvideo.
  --enable-muxer=avi,mov,s16le
  --enable-indev=lavfi
  --enable-encoder=rawvideo,pcm_s16le
  --enable-decoder=rawvideo,pcm_s16le,subrip,srt
  # Décodeurs audio pour la synchro.
  --enable-decoder=aac,ac3,eac3,mp3,flac,opus,vorbis
  --enable-encoder=srt
  # Filtres demandés, plus ceux que ffmpeg insère lui-même dans un graphe audio.
  --enable-filter=aresample,pan,aformat,anull,abuffer,abuffersink,format,null,color,sine
  # Nécessaires au fonctionnement (lecture de fichier, analyse des flux).
  --enable-protocol=file,pipe
  --enable-parser=aac,aac_latm,ac3,flac,mpegaudio,opus,vorbis
  --enable-bsf=aac_adtstoasc
)

if [ "$GOOS" = "windows" ]; then
  CONFIGURE_ARGS+=(--target-os=mingw32 --arch=x86_64 --extra-libs=-liconv)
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

smoke "$BUILD/ffmpeg$EXE" "$BUILD/ffprobe$EXE"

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
