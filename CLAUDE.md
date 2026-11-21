# todown

Téléchargeur de films : lien Letterboxd (film ou liste) → YTS → torrent → .mkv avec sous-titres FR/EN synchronisés.

## État et cap
- Aujourd'hui : CLI Go (`cmd/todown`), qui fait aussi l'hôte (`todown __serve`), + app desktop Wails (`desktop/`, module Go à part) qui en est le client. L'app Swift (`app/`) est retirée ; une ancienne installation (CLI + agents launchd) est reprise au premier lancement par `internal/migrate`.
- Cap : app multiplateforme installable par un non-dev. Plan : `docs/superpowers/plans/2026-11-20-distribution-multiplateforme.md` (à exécuter tâche par tâche, la tâche 0 est faite).

## Règles du projet
- Toute la logique métier est en Go (`internal/…`). L'interface affiche et appelle, rien de plus.
- Textes de l'interface et messages utilisateur en français.
- Pas de secret dans le dépôt (clé API OpenSubtitles injectée au build, identifiants dans le trousseau).
- Comportements à garder : meilleure qualité disponible par défaut, pas de seed, envoi limité à 20 Ko/s pendant le téléchargement, fichiers bruts et .srt supprimés après le .mkv, téléchargement sur le disque de destination, repli magnet si le .torrent est bloqué, 10 Go gardés libres.

## Commandes
- Go est installé via gvm : `export PATH=$HOME/.gvm/gos/go1.26/bin:$PATH GOROOT=$HOME/.gvm/gos/go1.26`
- Tests : `go test ./...` · formatage : `gofmt -l .` doit être vide · `go vet ./...`
- Module racine sans cgo : `CGO_ENABLED=0 go test ./...` et `CGO_ENABLED=0 go build ./cmd/todown`.
- App desktop (`desktop/`, cgo, Node de Homebrew) : `cd desktop && CGO_ENABLED=1 SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk wails3 package` → `desktop/build/bin/todown.app` (todown dedans). Tests : `go test .` dans `desktop/`.
- `TODOWN_MIGRATE=1` : force la migration de l'ancienne installation dans une version de dev (sinon une version `dev` ne migre jamais : elle déplacerait l'état du todown quotidien).
- `TODOWN_NO_MIGRATE=1` : désactive la migration pour toute version, release comprise.
- Ne pas installer par-dessus `~/.local/bin/todown` sans le dire : c'est le binaire utilisé au quotidien (construit depuis `~/dev/perso/torrent-downloader`).
