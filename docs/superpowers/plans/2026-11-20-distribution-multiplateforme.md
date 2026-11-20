# todown multiplateforme et installable par un non-dev — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal :** une app todown que quelqu'un qui n'est pas dev installe sur macOS, Windows ou Linux. Au premier lancement, elle vérifie et installe ses outils, fait choisir le dossier des films, puis demande le compte OpenSubtitles (étape facultative, reconfigurable ensuite).

**Architecture :**
- Le cœur Go existant (`internal/…`) devient une bibliothèque portable, qui contient toute la logique.
- L'interface macOS en Swift est remplacée par une app **Wails v3**, avec webview native sur les trois OS, qui appelle directement ce cœur Go (plus de sous-processus `todown json`).
- Les dépendances externes qu'un non-dev ne peut pas installer sont supprimées ou téléchargées par l'app elle-même :
  - transmission-daemon est remplacé par un moteur torrent intégré (anacrolix/torrent) ;
  - ffsubsync est remplacé par une synchro écrite en Go ;
  - ffmpeg et ffprobe sont téléchargés par l'app, avec une empreinte SHA-256 vérifiée.
- Le CLI `todown` reste disponible et utilise le même cœur.

**Tech Stack :**
- Go 1.26 ;
- Wails v3 (front en HTML/TS sans framework lourd) ;
- `github.com/anacrolix/torrent`, `github.com/zalando/go-keyring`, `github.com/gofrs/flock` ;
- ffmpeg et ffprobe en builds LGPL statiques, publiés en release GitHub de ce dépôt ;
- GitHub Actions avec une matrice macOS, Windows et Linux.

**Spec :** pas de document séparé. Les exigences viennent de la demande du 2026-11-20 et des choix déjà faits dans ce projet. Elles sont recopiées dans les « Contraintes globales » ci-dessous.

## Contraintes globales

- La logique métier est dans le Go (`internal/…`). L'interface ne fait qu'afficher et appeler.
- Les plateformes visées sont macOS 13+ (arm64 et amd64), Windows 10+ (amd64) et Linux (amd64 et arm64 ; distributions avec WebKitGTK 4.1).
- L'utilisateur final n'a besoin ni de Go ni d'aucun outil de développement : il télécharge un livrable propre à son OS (installateur de l'app, ou binaire autonome du CLI) et l'exécute. Go ne sert qu'à construire, sur la machine du développeur ou dans la CI.
- Aucun droit administrateur n'est demandé, ni à l'installation ni à l'exécution. Les outils sont installés dans le dossier de données de l'app, jamais dans le système.
- Aucun secret n'est stocké en clair : le compte OpenSubtitles va dans le trousseau de l'OS (Keychain, Windows Credential Manager, Secret Service).
- Au premier lancement, les étapes sont, dans l'ordre : **Outils → Dossier des films → Compte OpenSubtitles**. Le compte OpenSubtitles a un bouton « Passer ». Tout est reconfigurable dans les Réglages.
- Les textes de l'interface sont en français.
- Les comportements actuels sont conservés :
  - meilleure qualité disponible par défaut (films et listes ; l'aperçu présélectionne la version `default` choisie par le Go) ;
  - chaque film est un fichier posé directement dans le dossier choisi, sans sous-dossier : `(Année) Titre - 1h57.mkv` (ou `- 45min`), la durée étant lue en local dans le fichier vidéo avec ffprobe, sans appel d'API. La détection des films déjà présents reconnaît ce format et les deux anciens (`(Année) Titre - 1h57/Titre (Année).mkv` et `Titre (Année)/Titre (Année).mkv`) ;
  - pas de limite au nombre de téléchargements simultanés (pas de file d'attente) ;
  - tant qu'un film se télécharge ou se convertit (hors pause globale et hors attente du quota de sous-titres), l'ordinateur ne se met pas en veille de lui-même ; l'écran peut s'éteindre. macOS : `caffeinate -i -w <pid>` ; Windows : `SetThreadExecutionState(ES_CONTINUOUS|ES_SYSTEM_REQUIRED)` ; Linux : `systemd-inhibit --what=idle` (ou rien si absent). Repris de `keepAwake` dans `~/dev/perso/torrent-downloader/cmd/todown/watch.go` par `core.Run` (tâche 9) ;
  - retrait multiple : les téléchargements en cours sont arrêtés et leurs fichiers partiels effacés ; un film terminé est seulement retiré de todown, son `.mkv` reste sur le disque (jamais de suppression ni de mise à la Corbeille du film final) ; un film en cours de conversion est laissé tel quel et signalé ;
  - pas de seed ;
  - envoi plafonné à 20 Ko/s pendant le téléchargement ;
  - suppression des fichiers bruts et des `.srt` une fois le `.mkv` créé ;
  - fichiers bruts téléchargés sur le disque de destination ;
  - import de liste d'un coup dans `<emplacement>/<nom de la liste>` ;
  - repli sur le lien magnet si le `.torrent` est bloqué ;
  - 10 Go gardés libres sur le disque de destination.
- La clé d'API OpenSubtitles est celle de l'app (compte « consumer » todown), injectée au build par `-ldflags "-X …/opensubtitles.AppAPIKey=…"`. Elle ne doit jamais être commitée. L'utilisateur ne fournit que son identifiant et son mot de passe, sans email.
- Aucune régression du CLI : `go test ./...` passe à chaque tâche.

## Points de vigilance pour la relecture

1. **Premier lancement hors ligne ou réseau coupé pendant l'installation des outils.** L'utilisateur doit voir « Pas de connexion — Réessayer ». Aucun binaire tronqué ne doit rester installé. Testé dans la tâche 4 (`TestInstallInterruptedLeavesNothing`).
2. **Binaire téléchargé corrompu ou modifié** (mauvaise empreinte). Il doit être refusé et supprimé, avec un message clair. Testé dans la tâche 4 (`TestInstallRejectsBadChecksum`).
3. **Dossier des films choisi non inscriptible, ou disque externe débranché.** Le choix doit être refusé avec la raison. Si le dossier disparaît plus tard, l'app doit afficher « Dossier des films introuvable (disque débranché ?) » au lieu de planter. Testé dans la tâche 3 (`TestValidateFilmsDir`).
4. **Trousseau indisponible** (Linux sans Secret Service, session distante). L'app doit se rabattre sur un fichier `secrets.json` en mode 0600 et le signaler dans les Réglages. Testé dans la tâche 2 (`TestSecretsFallbackWhenKeyringUnavailable`).
5. **Mauvais identifiants OpenSubtitles saisis à l'onboarding.** Ils sont vérifiés à la saisie, et l'erreur précise « identifiant (pas l'email) ou mot de passe incorrect ». L'utilisateur peut corriger ou passer, et rien n'est enregistré tant que ce n'est pas valide. Testé dans la tâche 9 (`TestSetupOpenSubtitlesRejectsBadLogin`).

## Structure des fichiers

| Fichier | Rôle |
|---|---|
| `internal/paths/paths.go` (créé) | Dossiers par OS : config, données, état, outils, téléchargements |
| `internal/secrets/secrets.go` (créé) | Compte OpenSubtitles dans le trousseau, avec repli sur un fichier |
| `internal/config/config.go` (modifié) | Passe à `paths`, ajoute `SetupDone` et la validation du dossier |
| `internal/jobs/jobs.go`, `internal/lists/lists.go` (modifiés) | Verrous `gofrs/flock` au lieu de `syscall.Flock` ; dossier via `paths` |
| `internal/tools/manifest.go`, `tools.go` (créés) | Manifeste des outils par OS et architecture, vérification, installation |
| `internal/subsync/subsync.go` (créé) | Synchro des sous-titres en Go (remplace ffsubsync) |
| `internal/media/media.go` (modifié) | Utilise `tools.Path("ffmpeg")` ; `Sync` délègue à `subsync` |
| `internal/engine/engine.go` (créé) | Interface `Engine`, partagée par les deux moteurs |
| `internal/engine/embedded.go` (créé) | Moteur anacrolix intégré (par défaut) |
| `internal/engine/transmission.go` (créé) | Adaptateur vers `internal/transmission` (option avancée) |
| `internal/core/` (créé) | Ce que fait aujourd'hui `cmd/todown` : `Add`, `ImportList`, `Status`, `PauseAll`, `Finish`, le suivi. Partagé par le CLI et l'app |
| `internal/setup/setup.go` (créé) | État et actions de l'onboarding |
| `cmd/todown/*.go` (modifié) | Devient une fine couche CLI au-dessus de `internal/core` |
| `desktop/` (créé) | App Wails v3 : `main.go`, `services.go`, `frontend/` |
| `.github/workflows/tools.yml`, `release.yml` (créés) | Build d'ffmpeg LGPL ; build et packaging de l'app |
| `app/` (Swift) | Supprimé à la tâche 12 (le dessin de l'icône est dans `desktop/build/make-icon.swift`) |

---

### Task 0: point de départ versionné

**Faite le 2026-11-20** dans `~/dev/perso/todown` (module `github.com/abroudoux/todown`, branche `feat/multiplateforme`).

- [x] **Étape 1 :** `git add -A && git commit -m "chore: état initial todown (CLI + app macOS)"` sur `main`, puis `git switch -c feat/multiplateforme`.
- [x] **Étape 2 :** lancer `go test ./...`. Attendu : PASS.

### Task 1: dossiers par OS et verrous portables

**Fichiers :** créer `internal/paths/paths.go` et `internal/paths/paths_test.go` ; modifier `internal/jobs/jobs.go`, `internal/lists/lists.go` et `cmd/todown/main.go` (`downloadsDir`, `disk`, `freeBytes`).

**Interfaces :**
- Produit :
  - `paths.ConfigDir() string`, `paths.DataDir() string`, `paths.StateDir() string`, `paths.ToolsDir() string` et `paths.DownloadsDir() string`. Ils reposent sur `os.UserConfigDir` et `os.UserCacheDir` avec le sous-dossier `todown`, et `TODOWN_STATE_DIR` garde la priorité.
  - `paths.SameDisk(a, b string) bool` et `paths.FreeBytes(dir string) int64`, implémentés dans `paths_unix.go` et `paths_windows.go` (`GetDiskFreeSpaceExW`, `GetVolumePathNameW`).
  - `paths.MigrateLegacy() error`, qui déplace `~/.local/state/todown` vers `StateDir()` si l'ancien dossier existe et que le nouveau n'existe pas.

- [ ] **Étape 1 :** écrire les tests :
  - `TestStateDirHonoursEnv` (`TODOWN_STATE_DIR=/x` donne `/x`) ;
  - `TestMigrateLegacyMovesOnce` (un fichier `jobs.json` déplacé, un second appel ne fait rien) ;
  - `TestSameDiskSameDir` (`SameDisk(t.TempDir(), t.TempDir()) == true`).
- [ ] **Étape 2 :** `go test ./internal/paths/` doit échouer (FAIL), faute de paquet.
- [ ] **Étape 3 :** implémenter. Dans `jobs` et `lists`, remplacer `syscall.Flock` par `flock.New(path).TryLock()` et `.Lock()`.
- [ ] **Étape 4 :** `GOOS=windows go build ./... && GOOS=linux go build ./... && go test ./...` doit passer (PASS).
- [ ] **Étape 5 :** commit `feat(paths): dossiers et verrous portables`.

### Task 2: secrets dans le trousseau

**Fichiers :** créer `internal/secrets/secrets.go` et `secrets_test.go` ; modifier `internal/opensubtitles/opensubtitles.go`.

**Interfaces :**
- Produit :
  - `secrets.OpenSubtitles() (user, pass string, err error)` ;
  - `secrets.SetOpenSubtitles(user, pass string) error` ;
  - `secrets.ClearOpenSubtitles() error` ;
  - `secrets.Backend() string`, qui renvoie `"keyring"` ou `"file"`.
- Produit côté OpenSubtitles :
  - `opensubtitles.AppAPIKey` (variable remplie par ldflags) ;
  - `opensubtitles.New(httpClient) (*Client, error)`, qui lit d'abord les variables d'environnement (CLI, rétrocompatible), puis `secrets`, puis `AppAPIKey`.

- [ ] **Étape 1 :** écrire les tests :
  - `TestSecretsRoundTrip` (avec `keyring.MockInit()`, set puis get renvoie les mêmes valeurs, clear renvoie `""`) ;
  - `TestSecretsFallbackWhenKeyringUnavailable` (avec `keyring.MockInitWithError(errors.New("no dbus"))` : `Backend()=="file"`, et le fichier est en mode `0o600`).
- [ ] **Étape 2 :** lancer les tests. Attendu : FAIL.
- [ ] **Étape 3 :** implémenter. Service `todown`, clés `opensubtitles-user` et `opensubtitles-pass`.
- [ ] **Étape 4 :** `go test ./internal/secrets/ ./internal/opensubtitles/` doit passer (PASS).
- [ ] **Étape 5 :** commit.

### Task 3: config, dossier des films et état de l'onboarding

**Fichiers :** modifier `internal/config/config.go` et créer `config_test.go`.

**Interfaces :**
- Produit :
  - `config.Config{FilmsDir string; SetupDone bool; Engine string}`, où `Engine` vaut `"embedded"` (défaut) ou `"transmission"` ;
  - `config.ValidateFilmsDir(dir string) (string, error)`, qui résout le chemin, crée le dossier et vérifie l'écriture avec un fichier témoin ;
  - `config.FilmsDirAvailable() bool` ;
  - le fichier est déplacé vers `paths.ConfigDir()/config.json`.

- [ ] **Étape 1 :** écrire le test `TestValidateFilmsDir`, dont les cas sont :
  - un dossier temporaire inscriptible : ok ;
  - un dossier en `0o500` : erreur contenant `"pas inscriptible"` ;
  - `"~"` : résolu vers le dossier personnel ;
  - `""` : erreur `"dossier vide"`.
- [ ] **Étape 2 :** lancer le test. Attendu : FAIL.
- [ ] **Étape 3 :** implémenter. `SetFilmsDir` appelle `ValidateFilmsDir`.
- [ ] **Étape 4 :** lancer les tests. Attendu : PASS.
- [ ] **Étape 5 :** commit.

### Task 4: gestionnaire d'outils (vérifier et installer)

**Fichiers :** créer `internal/tools/manifest.go`, `internal/tools/tools.go` et `internal/tools/tools_test.go`.

**Interfaces :**
- Produit :
  - `type Tool struct{Name, Version, URL, SHA256, Bin string}`. `Bin` est le chemin du binaire dans l'archive.
  - `tools.Manifest(goos, goarch string) []Tool`, qui renvoie ffmpeg et ffprobe avec des URL de release GitHub de ce dépôt (`tools-ffmpeg-<version>`).
  - `type Check struct{Name string; Installed bool; Path string; Version string}`.
  - `tools.CheckAll() []Check`. Ordre de recherche : `paths.ToolsDir()`, puis le `PATH`, puis Homebrew sur macOS.
  - `tools.Install(ctx, t Tool, progress func(done, total int64)) error`.
  - `tools.Path(name string) (string, error)`.
- Comportement de `Install` :
  1. télécharger vers `ToolsDir()/.partial-<name>` ;
  2. vérifier l'empreinte SHA-256, refuser et supprimer si elle ne correspond pas ;
  3. extraire le zip ou le tar.xz ;
  4. `chmod 0o755` ;
  5. renommer de façon atomique vers `ToolsDir()/<name>[.exe]`.

- [ ] **Étape 1 :** écrire les tests avec `httptest.Server`, qui sert une archive contenant un faux binaire :
  - `TestInstallOK` (`Path("ffmpeg")` renvoie le fichier installé) ;
  - `TestInstallRejectsBadChecksum` (erreur contenant `"empreinte"`, aucun fichier dans `ToolsDir`) ;
  - `TestInstallInterruptedLeavesNothing` (contexte annulé en plein téléchargement : aucun `.partial-*` ni binaire) ;
  - `TestCheckAllPrefersToolsDir`.
- [ ] **Étape 2 :** lancer les tests. Attendu : FAIL.
- [ ] **Étape 3 :** implémenter. Ne jamais écrire hors de `ToolsDir()`.
- [ ] **Étape 4 :** `go test ./internal/tools/` doit passer (PASS).
- [ ] **Étape 5 :** modifier `internal/media/media.go` pour utiliser `tools.Path("ffmpeg")` et `tools.Path("ffprobe")`. Lancer `go test ./internal/media/`. Attendu : PASS.
- [ ] **Étape 6 :** commit.

### Task 5: builds ffmpeg publiés par le dépôt

**Fichiers :** créer `.github/workflows/tools.yml` et `scripts/build-ffmpeg.sh`.

Il faut un ffmpeg minimal sous LGPL, sans `--enable-gpl`, avec seulement ce dont todown a besoin :
- démuxeurs mov, mp4, matroska, avi et srt ;
- muxeur matroska ;
- décodeurs aac, ac3, eac3, mp3, flac, opus et vorbis, pour la synchro ;
- encodeur srt ;
- filtres aresample et pan.

Le workflow tourne sur une matrice : `macos-14` (arm64), `macos-13` (amd64), `windows-latest` (amd64 via MSYS2), `ubuntu-latest` (amd64) et `ubuntu-24.04-arm` (arm64). Il publie une release `tools-ffmpeg-7.1` avec les archives et un fichier `SHA256SUMS`.

- [ ] **Étape 1 :** lancer `workflow_dispatch`. Attendu : 5 archives et `SHA256SUMS` dans la release.
- [ ] **Étape 2 :** recopier les URL et les empreintes dans `manifest.go`. Ajouter `TestManifestCoversPlatforms` : chaque couple `darwin/arm64`, `darwin/amd64`, `windows/amd64`, `linux/amd64` et `linux/arm64` a exactement ffmpeg et ffprobe, avec une empreinte de 64 caractères hexadécimaux.
- [ ] **Étape 3 :** commit.

### Task 6: synchro des sous-titres en Go

**Fichiers :** créer `internal/subsync/subsync.go` et `subsync_test.go` ; modifier `internal/media/media.go`, où `Sync` délègue à `subsync`, et supprimer `SyncTool` et `ErrNoSyncTool`.

**Interfaces :**
- Produit : `subsync.Sync(ctx, ffmpeg, video, srtIn, srtOut string) (Result, error)`, avec `Result{Offset time.Duration; Ratio float64; Score float64}`.

**Algorithme (non déterminé par la signature) :**
1. `ffmpeg -i video -vn -ac 1 -ar 8000 -f s16le -` produit la piste audio.
2. Détection de voix par énergie, sur des fenêtres de 10 ms, avec un seuil adaptatif au 60ᵉ centile. Le résultat est une suite binaire `v`.
3. Les sous-titres sont convertis en une suite binaire `s` au même pas.
4. Pour chaque rapport de cadence dans `{1, 25/23.976, 23.976/25, 25/24, 24/25}`, on étire `s` et on fait une corrélation croisée par FFT. On retient le meilleur décalage, borné à ±10 min.
5. On garde le couple rapport/décalage de meilleur score. Si le score est inférieur à 0,5 fois le score obtenu sans décalage, les sous-titres sont recopiés tels quels et `Result.Score` est mis à 0.

- [ ] **Étape 1 :** préparer les données de test. Générer avec ffmpeg un `.wav` de 60 s, fait de bips aux instants des répliques d'un `.srt` de test, puis :
  - `TestSyncFindsOffset` : le `.srt` décalé de +3 s doit être recalé à ±0,1 s ;
  - `TestSyncFindsFramerate` : avec un étirement de 25/23.976, `Ratio` doit être à ±0,001 près ;
  - `TestSyncKeepsWhenNoSignal` : sur de l'audio silencieux, la sortie doit être identique à l'entrée.
- [ ] **Étape 2 :** lancer les tests. Attendu : FAIL.
- [ ] **Étape 3 :** implémenter. Pour la FFT, utiliser `gonum.org/v1/gonum/dsp/fourier`.
- [ ] **Étape 4 :** lancer les tests. Attendu : PASS.
- [ ] **Étape 5 :** comparer avec ffsubsync sur un vrai film déjà traité (The Matrix). L'écart d'offset doit être inférieur à 0,2 s.
- [ ] **Étape 6 :** commit.

### Task 7: interface moteur et adaptateur Transmission

**Fichiers :** créer `internal/engine/engine.go` et `internal/engine/transmission.go`, avec leurs tests.

**Interfaces :**
- Produit :
  ```go
  type Torrent struct{ Hash, Name, Path, Error string; Progress float64; Size, Left, Down, Up, ETA int64; Peers, Seeders int; State State; Added time.Time }
  type State int // Downloading, Paused, Checking, Queued, Done, Error
  type Engine interface {
      AddMetainfo(data []byte, dir string) (hash string, err error)
      AddMagnet(uri, dir string) (hash string, err error)
      Get(hash string) (Torrent, error)
      List() ([]Torrent, error)
      Start(hashes ...string) error
      Stop(hashes ...string) error
      Remove(hash string, deleteData bool) error
      SetUploadLimit(hash string, kbps int) error // 0 = illimité
      Close() error
  }
  ```
- Consomme : `internal/transmission` (inchangé).

- [ ] **Étape 0 :** à l'ouverture, l'adaptateur Transmission désactive la file d'attente du démon (`session-set` avec `download-queue-enabled: false`), pour que tous les films se téléchargent en même temps.
- [ ] **Étape 1 :** reprendre les tests du faux serveur RPC de `transmission_test.go` sous le nom `TestTransmissionEngine…`. Ajouter/Get/Stop/Remove doivent correspondre aux appels RPC attendus.
- [ ] **Étape 2 :** lancer les tests (FAIL), implémenter, relancer (PASS).
- [ ] **Étape 3 :** commit.

### Task 8: moteur torrent intégré

**Fichiers :** créer `internal/engine/embedded.go` et `embedded_test.go`.

**Interfaces :**
- Produit : `engine.NewEmbedded(dataDir string) (Engine, error)`.

**Comportement :**
- L'état des torrents est stocké dans `dataDir/torrents.db` (stockage bolt d'anacrolix), et reprend au redémarrage.
- Le seed s'arrête dès que le torrent est complet, sans réglage de ratio.
- L'envoi est limité par torrent pendant le téléchargement, avec `rate.Limiter`.
- Les ports d'écoute sont 42069 en TCP et en UDP, avec repli sur un port aléatoire. UPnP est activé.

- [ ] **Étape 1 :** écrire les tests :
  - `TestEmbeddedDownloadsFromLocalSeeder` : un second client anacrolix seede un fichier de 2 Mo dans le même test, et le moteur doit atteindre `Done` en moins de 30 s ;
  - `TestEmbeddedResumesAfterRestart` : fermer, rouvrir sur le même `dataDir`, et retrouver le même hash dans `List()` ;
  - `TestEmbeddedStopsSeedingWhenDone`.
- [ ] **Étape 2 :** lancer les tests (FAIL), implémenter, relancer (PASS).
- [ ] **Étape 3 :** commit.

### Task 9: `internal/core` et API de l'onboarding

**Fichiers :**
- créer `internal/core/core.go` en déplaçant `addTorrent`, `importList`, `lookupAll`, `pauseAll`, `finish`, `watch` et le calcul de place, depuis `cmd/todown` ;
- créer `internal/setup/setup.go` et `setup_test.go` ;
- alléger `cmd/todown/*.go` ;
- supprimer `cmd/todown/launchd.go` pour l'app. Le CLI garde `todown install` sur macOS seulement, derrière `//go:build darwin`.

**Interfaces :**
- Produit :
  - `core.New(cfg config.Config, eng engine.Engine) *Core` ;
  - les méthodes `Resolve(link)`, `Add(link, hash)`, `ImportList(link, parent)`, `Status()`, `Missing()`, `RemoveMissing(ids ...string)`, `PauseAll(bool)`, `Delete(hashes ...string) DeleteResult` et `Run(ctx)`. `Delete` reprend `apiDeleteMany` de `~/dev/perso/torrent-downloader/cmd/todown` (le `.mkv` final n'est jamais touché), et `Run`/`finish` reprennent `filmName`, `media.Duration` et `filmIn` du même dépôt, avec leurs tests. `Run` est la boucle de suivi : elle traite les films terminés et tourne tant que l'app est ouverte. Les types renvoyés sont ceux d'aujourd'hui (`apiStatus`, `apiResolved`…), déplacés tels quels.
  - `setup.State() SetupState`, avec `SetupState{Tools []tools.Check; FilmsDir string; FilmsDirOK bool; OpenSubtitles string; Done bool}`. `OpenSubtitles` vaut `"configured"`, `"skipped"` ou `"missing"`.
  - `setup.InstallMissing(ctx, progress func(tool string, done, total int64)) error`.
  - `setup.SetFilmsDir(dir string) error`.
  - `setup.SetOpenSubtitles(user, pass string) error`. Elle valide les identifiants par `/login` avant de les enregistrer.
  - `setup.SkipOpenSubtitles() error` et `setup.Finish() error`. `Finish` met `SetupDone` à true.

- [ ] **Étape 1 :** écrire les tests :
  - `TestSetupStateFresh` (rien d'installé : `Done == false`, `OpenSubtitles == "missing"`) ;
  - `TestSetupOpenSubtitlesRejectsBadLogin` (avec un faux serveur `/login` qui renvoie 401 : erreur contenant `"identifiant (pas l'email) ou mot de passe incorrect"` et rien dans `secrets`) ;
  - `TestSetupSkipThenConfigureLater`.
- [ ] **Étape 2 :** lancer les tests (FAIL), implémenter, relancer (PASS).
- [ ] **Étape 3 :** vérifier la non-régression du CLI : `go test ./...`, puis `todown status` et `todown list` sur l'état réel. Attendu : même sortie qu'avant.
- [ ] **Étape 4 :** commit.

### Task 14: processus hôte et API locale (à exécuter juste après la tâche 9, avant la tâche 10)

Le moteur intégré vit dans un processus. Pour que le CLI et l'app voient les mêmes téléchargements, un seul processus héberge `core.Core` et le moteur : `todown __serve`. Il remplace `__watch` et `todown watch`. Le CLI et l'app sont ses clients.

**Fichiers :** créer `internal/server/server.go` (API HTTP JSON), `internal/client/client.go` et leurs tests ; modifier `cmd/todown` pour que `todown json …`, `status`, `list` et l'ajout passent par le client.

**Interfaces :**
- Produit :
  - `server.Serve(ctx, c *core.Core) error` écoute sur `127.0.0.1:0` et écrit `paths.StateDir()/serve.json` (`{"port", "token", "pid"}`, mode 0600). Chaque requête doit porter l'en-tête `Authorization: Bearer <token>`. Les routes reprennent exactement les commandes `todown json …` actuelles (`resolve`, `add`, `status`, `pause-all`, `resume-all`, `delete-many`, `list-import`, `missing`, `missing-remove`, `films-dir`, `setup/*`) avec les mêmes JSON.
  - `client.Connect(ctx) (*Client, error)` lit `serve.json`. Si personne ne répond, il lance `todown __serve` en arrière-plan (détaché, journal dans `todown.log`) et attend jusqu'à 10 s.
  - L'hôte détient le verrou unique (celui de l'ancien suivi). Il s'arrête seul quand plus rien n'est en cours et qu'aucun client ne l'a appelé depuis 5 min. L'app envoie un `ping` toutes les 30 s tant qu'elle est ouverte.
- Consomme : `core.*` (tâche 9).

- [ ] **Étape 1 :** écrire les tests :
  - `TestServeRequiresToken` (401 sans jeton) ;
  - `TestClientStartsServerWhenAbsent`, avec un exécutable de test ;
  - `TestOnlyOneServer` (un second `Serve` échoue proprement pendant que le premier tourne) ;
  - `TestServerStopsWhenIdle`, avec un délai court injecté.
- [ ] **Étape 2 :** lancer les tests (FAIL), implémenter, relancer (PASS).
- [ ] **Étape 3 :** vérifier la non-régression du CLI sur un état temporaire : `todown <lien>`, puis `todown status` depuis un autre processus, qui doit voir la progression.
- [ ] **Étape 4 :** commit.

### Task 10: app Wails, onboarding au premier lancement

**Fichiers :** créer `desktop/main.go`, `desktop/services.go` et `desktop/frontend/{index.html,onboarding.ts,style.css}`.

**Interfaces :**
- Consomme : `setup.*` (tâche 9).
- Produit : le service Wails `Setup`, qui expose `State`, `InstallMissing`, `ChooseFilmsDir`, `SetOpenSubtitles`, `Skip` et `Finish`. `ChooseFilmsDir` ouvre le sélecteur de dossier natif de Wails. La progression de l'installation est émise par l'évènement `setup:progress`.

**Écrans** (s'affichent si `!State().Done`) :
1. **Outils.** Une ligne par outil (« ffmpeg — installé ✓ » ou « à installer »), un bouton « Installer » avec une barre de progression, puis « Continuer ». Message hors ligne : « Pas de connexion internet — Réessayer ».
2. **Dossier des films.** Proposition par défaut (`Films/todown` dans le dossier Vidéos de l'OS), un bouton « Choisir… », et le message d'erreur de `ValidateFilmsDir` s'il y en a un.
3. **Compte OpenSubtitles :**
   - texte d'aide : « Gratuit. Il sert à télécharger les sous-titres FR et EN (20 par jour avec un compte, 5 sans). » ;
   - un lien « Créer un compte » vers `https://www.opensubtitles.com/fr/users/sign_up` ;
   - les champs « Identifiant (pas l'email) » et « Mot de passe » ;
   - les boutons « Vérifier et continuer » et « Passer (à configurer plus tard dans les Réglages) ».
4. **C'est prêt.** Bouton « Commencer ».

- [ ] **Étape 1 :** écrire un test Go de `services.go` avec un faux `setup`. Il doit vérifier que `Finish` n'est accepté que si les outils sont installés et le dossier valide, et que le compte OpenSubtitles n'est pas obligatoire.
- [ ] **Étape 2 :** `wails3 dev` sur macOS. Vérifier à la main les 4 écrans, l'étape « Passer » et un dossier invalide refusé.
- [ ] **Étape 3 :** commit.

### Task 11: app Wails, écran principal, réglages et barre des menus

**Fichiers :** créer `desktop/frontend/{main.ts,settings.ts}` ; compléter `desktop/services.go`.

**Interfaces :**
- Consomme : `core.*` (tâche 9).
- Produit : le service `Todown`, qui expose `Resolve`, `Add`, `ImportList`, `Status`, `Missing`, `PauseAll`, `ResumeAll`, `Delete` et `Reveal`.

**Fonctionnalités à reprendre de l'app Swift :**
- bouton +, avec aperçu de film (table des versions) ou de liste (emplacement modifiable) ;
- liste des téléchargements avec progression, mise en pause, suppression ;
- bouton global ⏸/↻ selon `all_action` ;
- sélection multiple dans toutes les listes (Maj + clic, Maj + flèches, ⌘ + clic) et ⌫ pour supprimer la sélection après une seule confirmation ; dans « Non téléchargés », ⌫ retire les lignes ; le double-clic sur un film terminé le lance sans casser la sélection ;
- bouton « Non téléchargés » ;
- barre d'état ;
- glisser-déposer d'un lien.

**Réglages :**
- dossier des films ;
- compte OpenSubtitles (modifier ou supprimer), en indiquant le stockage utilisé (trousseau ou fichier) ;
- outils (état, réinstaller) ;
- moteur (intégré ou Transmission, option avancée) ;
- « Lancer au démarrage de la session ».

**Barre des menus et démarrage :**
- `core.Run` tourne tant que l'app est ouverte ;
- fermer la fenêtre laisse l'icône dans la barre des menus (zone de notification sous Windows et Linux) ;
- le menu de l'icône propose « Ouvrir » et « Quitter (les téléchargements s'arrêtent) » ;
- le lancement au démarrage passe par l'API Wails v3 : SMAppService sur macOS, clé `Run` sous Windows, fichier `.desktop` dans `~/.config/autostart` sous Linux.

- [ ] **Étape 1 :** écrire des tests Go des services, qui délèguent à un faux `core` : `PauseAll` puis `Status().AllAction == "resume"`, et `ImportList` qui transmet bien l'emplacement.
- [ ] **Étape 2 :** `wails3 dev`. Refaire à la main le parcours complet : ajouter A Child Is Waiting, importer une liste vers un disque externe, tout mettre en pause puis reprendre.
- [ ] **Étape 3 :** commit.

### Task 12: migration des utilisateurs actuels et retrait de l'app Swift

- [ ] **Étape 1 :** au premier lancement, si `~/.local/state/todown` existe, appeler `paths.MigrateLegacy()`. Ensuite :
  - reprendre `films_dir` ;
  - lire `OPENSUBTITLES_USERNAME` et `OPENSUBTITLES_PASSWORD` dans l'environnement ou dans l'ancien plist launchd, puis les ranger dans le trousseau ;
  - retirer les agents launchd `com.todown.watcher` et `com.todown.lists`.

  Les téléchargements en cours dans transmission-daemon restent gérés par le moteur `transmission`, jusqu'à ce que la file soit vide.
- [ ] **Étape 2 :** test `TestMigrateFromLegacy`, sur un faux `HOME` avec un `jobs.json` et un `config.json`.
- [ ] **Étape 3 :** supprimer `app/`. Mettre à jour `.gitignore`.
- [ ] **Étape 4 :** commit.

### Task 13: packaging et CI de release

**Fichiers :** créer `.github/workflows/release.yml`, `desktop/build/` (icônes générées depuis `desktop/build/make-icon.swift`, exportées en PNG 1024 et commitées) et `docs/installation.md`.

**Matrice et livrables :**

| Plateforme | Livrable | Signature |
|---|---|---|
| macOS | `todown.dmg` universel (arm64 + amd64) | Developer ID, avec hardened runtime et notarisation (`xcrun notarytool`). Secrets CI : `APPLE_ID`, `APPLE_TEAM_ID`, `APPLE_APP_PASSWORD`, `MACOS_CERT_P12` |
| Windows | `todown-setup.exe` (NSIS) | Installe WebView2 si absent. Signature Authenticode si `WINDOWS_CERT_PFX` est fourni ; sinon release marquée « non signée » |
| Linux | `todown.AppImage` et `todown.deb` | Le `.deb` déclare `libwebkit2gtk-4.1-0` |

Le CLI est aussi publié seul, sous forme de binaires autonomes compilés en croisé avec `CGO_ENABLED=0` (`todown_<version>_<os>_<arch>.tar.gz`, et `.zip` pour Windows), pour darwin/arm64, darwin/amd64, windows/amd64, linux/amd64 et linux/arm64, avec un fichier `SHA256SUMS`. goreleaser est déjà installé sur la machine du développeur ; la configuration est dans `.goreleaser.yaml`.

`OPENSUBTITLES_APP_KEY` est injecté par ldflags depuis un secret CI. Une release se déclenche par un tag `v*`.

- [ ] **Étape 1 :** pousser le tag `v0.1.0-rc1`. Attendu : 4 livrables de l'app, plus les 5 archives du CLI et `SHA256SUMS`, dans la release. En local, `goreleaser build --snapshot --clean` doit produire les 5 binaires du CLI, et `file` doit confirmer l'OS et l'architecture de chacun.
- [ ] **Étape 2 :** test sur machine vierge (VM macOS, VM Windows 11, Ubuntu 24.04 live). Installer, faire l'onboarding complet sans terminal, télécharger un film du domaine public avec sous-titres. Attendu : un `.mkv` avec les pistes FR et EN dans le dossier choisi.
- [ ] **Étape 3 :** rédiger `docs/installation.md` pour quelqu'un qui n'est pas dev : télécharger, ouvrir, avertissement Windows « éditeur inconnu » si non signé, compte OpenSubtitles.
- [ ] **Étape 4 :** commit et tag `v0.1.0`.

---

## Décisions à prendre par l'utilisateur avant la tâche 13

1. **Compte Apple Developer (99 $ par an).** Sans lui, macOS bloque l'app (« endommagée ») chez quelqu'un qui n'est pas dev.
2. **Certificat Windows** (environ 200 à 400 € par an). Sans lui, SmartScreen affiche un avertissement, et l'utilisateur peut quand même passer.
3. **Clé « consumer » OpenSubtitles au nom de todown**, à créer sur opensubtitles.com/consumers.
4. **Dépôt public ou privé et cadre de diffusion.** L'app télécharge depuis YTS des films protégés par le droit d'auteur. La diffuser t'expose (article L335-2-1 du CPI) et expose les utilisateurs (Arcom). Un cercle restreint et un dépôt privé limitent ce risque, sans le supprimer.

## Ordre et jalons

- **Tâches 0 à 3 :** fondations portables. Le CLI tourne sous Windows et Linux, avec Transmission installé à la main.
- **Tâches 4 à 6 :** plus besoin de brew ni de Python. Les outils s'installent tout seuls.
- **Tâches 7 à 9, puis 14 :** plus besoin de Transmission. Le cœur est prêt pour une interface, et un seul processus héberge le moteur pour le CLI et l'app.
- **Tâches 10 à 12 :** app multiplateforme avec onboarding, à parité avec l'app Swift.
- **Tâche 13 :** livrables installables.

**Estimation :** 6 à 8 semaines à temps partiel. Le plus risqué : la tâche 6 (qualité de la synchro, comparée à ffsubsync) et la tâche 13 (signature et notarisation).
