#!/bin/bash
# Publishes the version in VERSION as a GitHub release (tag v<VERSION>) with
# todown.dmg, todown.exe and SHA256SUMS, notes from docs/versions/<VERSION>.md.
#
#   scripts/release.sh
#
# All the checks come first: nothing is built, tagged or published unless
# they pass.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"

VERSION="$(tr -d '[:space:]' < VERSION)"
TAG="v$VERSION"
NOTES="docs/versions/$VERSION.md"

fail() { echo "✗ $*" >&2; exit 1; }

command -v git >/dev/null || fail "git introuvable"
command -v gh >/dev/null || fail "gh (GitHub CLI) introuvable"

[[ -z "$(git status --porcelain)" ]] || fail "l'arbre de travail n'est pas propre : commite ou range tes changements avant de publier"
git rev-parse -q --verify "refs/tags/$TAG" >/dev/null && fail "le tag $TAG existe déjà en local"
git ls-remote --exit-code --tags origin "refs/tags/$TAG" >/dev/null 2>&1 && fail "le tag $TAG existe déjà sur origin"
[[ -f "$NOTES" ]] || fail "les notes de version manquent : $NOTES"
gh auth status >/dev/null 2>&1 || fail "gh n'est pas connecté : lance « gh auth login »"
# The tag must point at the commit that is built, so that commit has to be on
# origin already.
git fetch -q origin || fail "impossible de contacter origin"
git merge-base --is-ancestor HEAD origin/main || fail "le commit à publier n'est pas sur origin/main : pousse-le d'abord"

echo "Publication de todown $VERSION (tag $TAG)."
echo "Le script va pousser le tag $TAG vers origin puis publier la release : c'est visible de tous."
read -r -p "Continuer ? [o/N] " answer
[[ "$answer" == "o" || "$answer" == "O" ]] || fail "abandon, rien n'a été publié"

scripts/build.sh --release

(cd build && shasum -a 256 todown.dmg todown.exe > SHA256SUMS)

git tag "$TAG"
git push origin "$TAG"
gh release create "$TAG" build/todown.dmg build/todown.exe build/SHA256SUMS --verify-tag \
  --title "todown $VERSION" --notes-file "$NOTES"
echo "✓ todown $VERSION publié"
