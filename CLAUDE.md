# todown

Téléchargeur de films : lien Letterboxd (film ou liste) → YTS → torrent → .mkv avec sous-titres FR/EN synchronisés.

## État et cap
- Un seul binaire par plateforme : l'app desktop Wails (`desktop/`, module Go à part) est aussi, avec des arguments, la ligne de commande (`internal/cli`) et l'hôte (`todown __serve`), qu'elle lance depuis son propre exécutable. `cmd/todown` est la même ligne de commande seule, sans cgo.
- C'est le todown utilisé au quotidien sur ce Mac : `~/Applications/todown.app`, commande `~/.local/bin/todown` (lien vers le binaire de l'app), état dans `~/Library/Application Support/todown`. L'ancienne installation (`torrent-downloader`, app Swift, agent launchd) a été reprise par `internal/migrate`.
- Cap : app multiplateforme installable par un non-dev. Plan : `docs/superpowers/plans/2026-11-20-distribution-multiplateforme.md`.

## Règles du projet
- Toute la logique métier est en Go (`internal/…`). L'interface affiche et appelle, rien de plus.
- Textes de l'interface et messages utilisateur en français. Pas de fichier texte à côté des binaires : ce que l'utilisateur doit savoir est dans l'app.
- Pas de secret dans le dépôt ni dans les binaires donnés : chaque utilisateur saisit sa propre clé API OpenSubtitles dans l'app (`opensubtitles.AppAPIKey` reste vide), identifiants dans le trousseau.
- Comportements à garder : meilleure qualité disponible par défaut, pas de seed, envoi limité à 20 Ko/s pendant le téléchargement, fichiers bruts et .srt supprimés après le .mkv, téléchargement sur le disque de destination, repli magnet si le .torrent est bloqué, 10 Go gardés libres. Un refus ou un quota OpenSubtitles fait attendre le film (24 h sans heure de reprise connue), jamais créé sans sous-titres.

## Commandes
- Go est installé via gvm : `export PATH=$HOME/.gvm/gos/go1.26/bin:$PATH GOROOT=$HOME/.gvm/gos/go1.26`
- Tests : `go test ./...` · formatage : `gofmt -l .` doit être vide · `go vet ./...`
- Module racine sans cgo : `CGO_ENABLED=0 go test ./...` et `CGO_ENABLED=0 go build ./cmd/todown`.
- Tests de l'app : `cd desktop && CGO_ENABLED=1 SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk go test .`
- Construction : `scripts/build.sh` → `build/todown.dmg` (macOS : `todown.app` à glisser dans Applications, une app étant un dossier) et `build/todown.exe` (Windows), un fichier chacun. `build/` est ignoré par Git : les fichiers à donner se trouvent sur la page Releases de `abroudoux/todown`. Version : `VERSION` + `-dev.<horodatage>`.
- `scripts/build.sh --release` construit la version exacte de `VERSION` (sans `-dev`, sans empreinte, donc sans recompilation au lancement). `scripts/release.sh` la publie (tag `v<VERSION>`, `todown.dmg`, `todown.exe`, `SHA256SUMS`, notes de `docs/versions/<VERSION>.md`) ; il refuse un arbre sale ou un tag existant, et se lance à la main. Seule une version publiée vérifie les mises à jour depuis l'app.
- `scripts/build.sh --install` : construit puis installe l'app dans `~/Applications` et la commande dans `~/.local/bin`. L'app installée ainsi se recompile toute seule au lancement quand le code a changé (`internal/devbuild`, journal dans `~/Library/Application Support/todown/build.log`).
- Migration : seule une version publiée exacte (`1.2.3`) migre. `TODOWN_MIGRATE=1` la force, `TODOWN_NO_MIGRATE=1` la désactive.
- Ne jamais lancer un binaire de test (agent, test manuel) sur le vrai HOME sans `TODOWN_NO_MIGRATE=1` : l'état de `~/Library/Application Support/todown` est celui du todown quotidien.
