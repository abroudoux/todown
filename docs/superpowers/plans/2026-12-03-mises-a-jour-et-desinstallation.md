# Mises à jour et désinstallation — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** publier des versions de todown sur GitHub Releases, faire détecter et installer les mises à jour par l'app, et permettre une désinstallation complète sur macOS, Windows et Linux.

**Architecture:** deux paquets Go nouveaux. `internal/update` lit la dernière release (API GitHub), choisit le fichier du système, le télécharge, vérifie son SHA-256 et remplace l'app. `internal/uninstall` arrête les téléchargements via l'hôte, puis retire localement tout ce que todown a installé, l'app en dernier. L'app (`desktop/`) n'affiche et n'appelle que ces paquets. `scripts/release.sh` publie avec `gh`.

**Tech Stack:** Go 1.26, Wails v3.1.0 (TypeScript + Vite), `gh`, `hdiutil`/`ditto` (macOS), registre HKCU (Windows), `xdg-mime` (Linux).

**Spec:** `docs/superpowers/specs/2026-12-03-mises-a-jour-et-desinstallation-design.md`

## Global Constraints

- Go via gvm : `export PATH=$HOME/.gvm/gos/go1.26/bin:$PATH GOROOT=$HOME/.gvm/gos/go1.26`.
- Le module racine se construit sans cgo : `CGO_ENABLED=0 go test ./...` et `CGO_ENABLED=0 go build ./cmd/todown`. Tests de l'app : `cd desktop && CGO_ENABLED=1 SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk go test .`. `gofmt -l .` doit être vide et `go vet ./...` propre.
- Logique en Go dans `internal/…`. L'interface affiche et appelle, rien de plus. Tous les textes visibles sont en français.
- Aucun secret dans le dépôt ni dans les binaires. Aucune clé ni aucun mot de passe dans les journaux.
- **Un test ne touche jamais au vrai HOME.** Chaque test de `update` et de `uninstall` isole `HOME`, `XDG_*`, `APPDATA`/`LOCALAPPDATA` et `TODOWN_STATE_DIR` sur `t.TempDir()`, et remplace le trousseau, le registre et les commandes système par des faux.
- **La désinstallation ne touche jamais un `.mkv` ni le dossier des films.**
- Seule une version publiée (`version.IsRelease`) vérifie les mises à jour.
- Dépôt des releases : `abroudoux/todown`. API : `https://api.github.com/repos/abroudoux/todown/releases/latest`.
- Noms des fichiers d'une release : `todown.dmg` (macOS), `todown.exe` (Windows), `todown-linux-<arch>` (Linux, non publié pour l'instant), `SHA256SUMS` (format `sha256sum` : `<hex>  <nom>`).
- Première version : `0.1.0`. Tag : `v<VERSION>`. Notes : `docs/versions/<VERSION>.md`.
- Commits : messages en français, conventionnels, terminés par `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Ne jamais pousser.

## Review Focus

1. **Remplacement interrompu** (disque plein, dmg illisible, renommage refusé) : l'app en place reste intacte et lançable. Test : `TestInstallDarwinKeepsOldAppOnCopyFailure` (Task 2).
2. **Empreinte absente ou fausse** dans `SHA256SUMS` : refus avant tout remplacement, et fichier téléchargé supprimé. Test : `TestDownloadRejectsMissingOrWrongSum` (Task 2).
3. **Désinstallation avec des films dans le dossier de téléchargement brut ou dans le dossier des films** : seuls les fichiers des torrents suivis partent, tout `.mkv` reste. Test : `TestRunKeepsFilms` (Task 4).
4. **Pas de réseau ou limite de l'API GitHub atteinte (403)** au lancement : aucune erreur affichée en vérification automatique ; message clair en vérification manuelle. Test : `TestLatestRateLimited` (Task 1) et `TestCheckAutoIsSilentOnError` (Task 3).
5. **Lien `~/.local/bin/todown` qui pointe vers une autre installation** (les sources de développement, un autre bundle) : il n'est pas supprimé. Test : `TestRunKeepsForeignCommandLink` (Task 4).

---

### Task 1 : détecter une nouvelle version

**Files:**
- Create: `internal/update/release.go`
- Create: `internal/update/release_test.go`
- Modify: `internal/config/config.go` (champ `UpdateSkipped`)

**Interfaces:**
- Consumes: `version.Compare(a, b string) int`, `version.IsRelease(v string) bool`, `config.Load/Save`.
- Produces:
  - `var APIURL = "https://api.github.com/repos/abroudoux/todown/releases/latest"` (remplaçable par les tests)
  - `type Asset struct { Name, URL string; Size int64 }`
  - `type Release struct { Version, Notes, PageURL string; Asset Asset; SumsURL string }`. `Version` est sans `v`, `Asset` est le fichier du système, et `SumsURL` est vide si `SHA256SUMS` manque.
  - `func AssetName(goos, goarch string) string`
  - `func Latest(ctx context.Context, hc *http.Client) (Release, error)`. Elle renvoie `ErrNoAsset` si la release n'a pas de fichier pour ce système.
  - `var ErrNoAsset`
  - `func Offer(current string, r Release, manual bool) bool`. Elle répond vrai si `r` est à proposer : `current` est une release, `r` est plus récente, et, en vérification automatique, `r.Version` n'est pas `config.Load().UpdateSkipped`.
  - `func Skip(v string) error`
  - `config.Config.UpdateSkipped string` (JSON `update_skipped,omitempty`)

- [ ] **Step 1 : écrire les tests qui échouent** dans `internal/update/release_test.go`. Un `httptest.Server` sert un JSON de release réaliste (`tag_name`, `body`, `html_url`, `assets[].name/browser_download_url/size`).
  - `TestAssetName` :
    - `AssetName("darwin","arm64") == "todown.dmg"`
    - `AssetName("windows","amd64") == "todown.exe"`
    - `AssetName("linux","amd64") == "todown-linux-amd64"`
    - `AssetName("freebsd","amd64") == ""`
  - `TestLatestParsesRelease` : avec `tag_name` `"v0.2.0"` → `Version == "0.2.0"`, `Notes` = le `body`, `Asset.Name == AssetName(runtime.GOOS, runtime.GOARCH)`, `SumsURL` non vide.
  - `TestLatestNoAssetForThisSystem` : sans fichier pour le système → `errors.Is(err, ErrNoAsset)`.
  - `TestLatestRateLimited` : réponse 403 → l'erreur contient `"GitHub"` et n'est pas `ErrNoAsset`.
  - `TestOffer` (après isolation de `HOME` et du dossier de configuration) :
    - `Offer("0.1.0", r("0.2.0"), false)` est vrai ;
    - `Offer("0.2.0", r("0.2.0"), false)` est faux ;
    - `Offer("0.1.0-dev.123", r("0.2.0"), false)` est faux ;
    - après `Skip("0.2.0")` : `Offer("0.1.0", r("0.2.0"), false)` est faux, `Offer("0.1.0", r("0.2.0"), true)` est vrai, et `Offer("0.1.0", r("0.3.0"), false)` est vrai.

- [ ] **Step 2 : vérifier l'échec.** Commande : `CGO_ENABLED=0 go test ./internal/update/`. Attendu : la compilation échoue (paquet vide).

- [ ] **Step 3 : implémenter.**
  - `Latest` envoie `Accept: application/vnd.github+json` et un `User-Agent: todown/<version>`, sans jeton.
  - Elle applique un délai de 15 s via `ctx`.
  - Sur un statut autre que 200, elle renvoie `fmt.Errorf("GitHub a répondu %d", code)`.
  - Ajouter le champ `UpdateSkipped` à `config.Config`.

- [ ] **Step 4 : vérifier.** Commande : `CGO_ENABLED=0 go test ./internal/update/ ./internal/config/`. Attendu : PASS.

- [ ] **Step 5 : commiter.** Message : `feat(mise à jour): détection de la dernière version publiée`.

### Task 2 : télécharger, vérifier et remplacer l'app

**Files:**
- Create: `internal/update/install.go` (commun : `Download`, `Target`, `CleanOld`)
- Create: `internal/update/install_darwin.go`, `install_windows.go`, `install_linux.go`, `install_other.go`
- Create: `internal/update/install_test.go`, `install_darwin_test.go`

**Interfaces:**
- Consumes: `Release` (Task 1).
- Produces:
  - `func Download(ctx context.Context, hc *http.Client, r Release, dir string, progress func(done, total int64)) (string, error)`. Elle télécharge `r.Asset` dans `dir` et vérifie son SHA-256 avec `SHA256SUMS`. En cas d'erreur, le fichier est supprimé.
  - `var ErrBadSum`
  - `func Target(exe string) string` : ce qui est remplacé. Sur macOS, c'est le bundle `…/todown.app` déduit de `…/todown.app/Contents/MacOS/todown`. Ailleurs, c'est `exe`.
  - `func Install(downloaded, exe string) (relaunch func() error, err error)` : remplace `Target(exe)`. Elle renvoie la fonction qui lance la nouvelle version. L'appelant quitte ensuite.
  - `func CleanOld(exe string)` : supprime `todown.exe.old` (Windows) ou `.todown-old.app` (macOS) laissés par une mise à jour.
  - `var ErrNotWritable` : le dossier de l'app n'est pas modifiable.
  - Variable de paquet remplaçable par les tests : `var run = func(name string, args ...string) error` (exécute avec `proc.Hide`).

- [ ] **Step 1 : écrire les tests qui échouent.**
  - `TestDownloadVerifiesSum` : un serveur sert le fichier et un `SHA256SUMS` correct. Attendu : un chemin renvoyé, un contenu identique, et `progress` appelé avec `total` = la taille.
  - `TestDownloadRejectsMissingOrWrongSum` : deux sous-cas, une empreinte fausse puis le nom absent de `SHA256SUMS`. Attendu : `errors.Is(err, ErrBadSum)`, et `dir` ne contient plus aucun fichier.
  - `TestTarget` :
    - `Target("/A/todown.app/Contents/MacOS/todown") == "/A/todown.app"` sous darwin ;
    - un chemin hors bundle renvoie l'exe.
  - `TestInstallDarwinSwapsBundle` (`install_darwin_test.go`) :
    - **Préparation :** un faux bundle `tmp/Apps/todown.app` avec `Contents/MacOS/todown` contenant `"ancien"`. Le faux `run` simule `hdiutil attach` en créant le point de montage avec `todown.app` contenant `"nouveau"`, `ditto` copie réellement, et `hdiutil detach` ne fait rien.
    - **Attendu :** `tmp/Apps/todown.app/Contents/MacOS/todown` contient `"nouveau"`, et ni `.todown-old.app` ni `.todown-update.app` ne restent.
  - `TestInstallDarwinKeepsOldAppOnCopyFailure` : le faux `ditto` échoue. Attendu : une erreur, et l'ancien bundle contient toujours `"ancien"`.
  - `TestInstallRenameSwapsBinary` (pour Windows et Linux, sur un vrai fichier temporaire, via la fonction commune `swapFile(newPath, exe string) error`) : après l'échange, `exe` a le nouveau contenu, et sous Windows `exe+".old"` existe jusqu'à `CleanOld`.

- [ ] **Step 2 : vérifier l'échec.** Commande : `CGO_ENABLED=0 go test ./internal/update/`. Attendu : FAIL, fonctions non définies.

- [ ] **Step 3 : implémenter.**
  - **Téléchargement :** dans `dir`, sous le nom `<asset>.part`, renommé une fois l'empreinte vérifiée.
  - **macOS :**
    - `hdiutil attach -nobrowse -readonly -noautoopen -mountpoint <tmp> <dmg>`, puis `ditto <mnt>/todown.app <parent>/.todown-update.app`, puis `hdiutil detach <mnt>` (toujours, même en cas d'erreur).
    - Ensuite : renommer le bundle courant en `.todown-old.app`, renommer `.todown-update.app` en `todown.app`, puis supprimer `.todown-old.app`. Si le second renommage échoue, remettre l'ancien en place.
    - Relance : `open -n <bundle>`.
    - Si `<parent>` n'est pas modifiable (test d'écriture d'un fichier temporaire) : renvoyer `ErrNotWritable` avant tout.
  - **Windows :** `swapFile` écrit `exe+".new"`, renomme `exe` en `exe+".old"`, puis renomme `.new` en `exe`. Relance : `exec.Command(exe).Start()`.
  - **Linux :** `swapFile` avec un renommage atomique, sans `.old`, en gardant le mode `0755`.
  - **Autres systèmes :** `Install` renvoie `ErrNoAsset`.

- [ ] **Step 4 : vérifier.**
  - Commandes : `CGO_ENABLED=0 go test ./internal/update/`, puis `GOOS=windows CGO_ENABLED=0 go vet ./internal/update/` et `GOOS=linux CGO_ENABLED=0 go vet ./internal/update/`.
  - Attendu : PASS et vet propre.

- [ ] **Step 5 : commiter.** Message : `feat(mise à jour): téléchargement vérifié et remplacement de l'app`.

### Task 3 : la mise à jour dans l'app

**Files:**
- Create: `desktop/updates.go`, `desktop/updates_test.go`
- Modify: `desktop/main.go` (service, `update.CleanOld` au démarrage, vérification au lancement puis toutes les 24 h)
- Modify: `desktop/settings.go` (`Version`, `VersionLabel`), `desktop/frontend/index.html`, `main.ts`, `settings.html`, `settings.ts`, `style.css`
- Regenerate: `desktop/frontend/bindings/…` (`wails3 generate bindings -clean=true -ts -i`)

**Interfaces:**
- Consumes: `update.Latest`, `update.Offer`, `update.Skip`, `update.Download`, `update.Install`, `update.ErrNotWritable` (Tasks 1 et 2).
- Produces : le service `Updates` exposé à l'interface.
  - `type UpdateOffer struct { Version string `json:"version"`; Notes string `json:"notes"`; Title string `json:"title"` }`. `Title` vaut « todown 0.2.0 est disponible ».
  - `func (u *Updates) Check(ctx context.Context, manual bool) (*UpdateOffer, error)`. Elle renvoie `nil` s'il n'y a rien à proposer. En mode automatique, toute erreur donne `nil, nil`. En mode manuel, l'erreur est renvoyée et l'absence de mise à jour donne `nil, nil` ; l'interface affiche alors « todown est à jour (0.1.0) ».
  - `func (u *Updates) Later(version string) error` appelle `update.Skip`.
  - `func (u *Updates) Install(ctx context.Context) error`. Elle télécharge l'offre courante en émettant l'événement `UpdateProgressEvent = "update:progress"` (`{done, total}`), installe, relance, puis quitte l'app via la fonction `quit` injectée. Avec `ErrNotWritable`, elle ouvre le dmg téléchargé dans le Finder et renvoie l'erreur « Le dossier de todown n'est pas modifiable : le fichier est ouvert, glisse todown dans Applications. »
  - `UpdateOfferEvent = "update:offer"` est émis par la vérification automatique quand il y a une offre.

- [ ] **Step 1 : écrire les tests qui échouent** dans `desktop/updates_test.go`. `update.APIURL` pointe vers un `httptest.Server`, et `version.Version` est remplacé le temps du test.
  - `TestCheckOffersNewerRelease` : en `0.1.0` avec une release `v0.2.0` → `Version == "0.2.0"` et `Title == "todown 0.2.0 est disponible"`.
  - `TestCheckAutoIsSilentOnError` : un serveur en 403 → `Check(ctx, false)` renvoie `nil, nil`, et `Check(ctx, true)` renvoie une erreur.
  - `TestLaterHidesVersionFromAutoCheck` : après `Later("0.2.0")`, `Check(ctx, false)` donne `nil` et `Check(ctx, true)` donne l'offre.
  - `TestDevBuildNeverChecks` : en `0.1.0-dev.1` → `nil, nil`, et le serveur n'a reçu aucune requête.

- [ ] **Step 2 : vérifier l'échec.** Commande : `cd desktop && CGO_ENABLED=1 SDKROOT=… go test -run 'Check|Later|DevBuild' .`. Attendu : FAIL.

- [ ] **Step 3 : implémenter le service et le câblage.**
  - Dans `main.go` :
    - appeler `update.CleanOld(exe)` au démarrage ;
    - enregistrer le service ;
    - une goroutine appelle `Check(ctx, false)` 10 s après le lancement, puis toutes les 24 h, et émet `UpdateOfferEvent`.
  - Dans l'interface (fenêtre principale) :
    - une fenêtre modale « todown 0.2.0 est disponible » affiche les notes (texte, lignes `- ` rendues en liste) ;
    - deux boutons : « Mettre à jour » et « Plus tard » ;
    - pendant l'installation, une barre de progression et le texte « Téléchargement… », puis « Installation… ».
  - Dans les Réglages :
    - une ligne « Version 0.1.0 » (pour une version de développement : « Version de développement (se recompile depuis les sources) ») ;
    - un bouton « Rechercher une mise à jour », masqué pour une version de développement, qui ouvre la même fenêtre ou affiche « todown est à jour ».

- [ ] **Step 4 : vérifier.** Commandes : `cd desktop && CGO_ENABLED=1 SDKROOT=… go test .`, puis `cd desktop/frontend && npx tsc --noEmit && npm run build`. Attendu : PASS et construction sans erreur.

- [ ] **Step 5 : commiter.** Message : `feat(mise à jour): proposition et installation depuis l'app`.

### Task 4 : retrait local de todown

**Files:**
- Create: `internal/uninstall/uninstall.go`, `uninstall_test.go`
- Create: `internal/uninstall/agent_darwin.go`, `agent_other.go` (retrait des agents launchd, labels repris de `internal/cli/launchd.go`)
- Create: `internal/uninstall/self_windows.go`, `self_other.go` (suppression de l'app)
- Modify: `internal/deeplink/register.go`, `register_windows.go`, `register_linux.go`, `register_other.go` (`Unregister`)
- Modify: `internal/secrets/secrets.go` (`ClearAll`)
- Modify: `internal/cli/launchd.go` (utilise `uninstall.RemoveAgents` au lieu de sa propre suppression)

**Interfaces:**
- Consumes: `paths.ConfigDir/DataDir/StateDir/LegacyStateDir`, `update.Target(exe)` (Task 2).
- Produces:
  - `type Item struct { Label, Path string }`
  - `func Plan(exe string) []Item` : ce qui sera retiré, pour la confirmation. Les libellés sont en français : « L'app todown », « La commande todown (~/.local/bin/todown) », « Réglages, état et journal », « ffmpeg et ffprobe téléchargés », « Identifiants OpenSubtitles et Transmission », « Liens todown:// », « Agent de relance ». Seuls les éléments présents sont listés.
  - `func Run(exe string) []error` : retire tout ce que `Plan` liste, l'app en dernier, et continue après une erreur. Sous Windows, la suppression de l'exe est confiée à `cmd /c ping -n 4 127.0.0.1 >nul & del /f /q "<exe>"`, lancé caché (`proc.Hide`) et détaché.
  - `func RemoveAgents() error` (macOS ; ne fait rien ailleurs).
  - `deeplink.Unregister() error` : Windows supprime `HKCU\Software\Classes\todown` ; Linux supprime `~/.local/share/applications/todown-url.desktop` et lance `update-desktop-database` s'il existe ; macOS ne fait rien.
  - `secrets.ClearAll() error` : supprime la clé API, le compte OpenSubtitles et les identifiants Transmission du trousseau, puis le fichier de secrets.

- [ ] **Step 1 : écrire les tests qui échouent** dans `internal/uninstall/uninstall_test.go`. Une fonction `isolate(t)` place `HOME`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `APPDATA`, `LOCALAPPDATA` et `TODOWN_STATE_DIR` sous `t.TempDir()` ; le trousseau est remplacé par `keyring.MockInit()`.
  - `TestPlanListsOnlyWhatExists` : HOME vide → aucun élément sauf l'app. Après création du dossier de configuration et de `tools/` : « Réglages, état et journal » et « ffmpeg et ffprobe téléchargés » apparaissent.
  - `TestRunRemovesEverythingListed` :
    - **Préparation :** créer la configuration, l'état, `tools/ffmpeg`, un lien `~/.local/bin/todown` vers `exe`, un faux exe, et des secrets (`secrets.SetAPIKey("x")`).
    - **Attendu :** après `Run(exe)`, aucun de ces chemins n'existe, `secrets.HasAPIKey()` est faux, et `Run` ne renvoie aucune erreur.
  - `TestRunKeepsFilms` : un dossier de films `~/films` contenant `A.mkv`, et un `B.mkv` dans `DataDir/downloads`. Attendu après `Run` : `~/films/A.mkv` existe, ainsi qu'une copie de `B.mkv` déplacée dans `~/films`. Tout `.mkv` trouvé dans un dossier retiré est d'abord déplacé dans `config.FilmsDir()`, jamais supprimé.
  - `TestRunKeepsForeignCommandLink` : `~/.local/bin/todown` pointe vers un autre fichier. Attendu après `Run(exe)` : le lien existe toujours.
  - Dans `internal/deeplink`, `TestUnregisterLinux` (sous `//go:build linux`, sinon ignoré) : après `Register` puis `Unregister`, le fichier `.desktop` n'existe plus.

- [ ] **Step 2 : vérifier l'échec.** Commande : `CGO_ENABLED=0 go test ./internal/uninstall/ ./internal/deeplink/`. Attendu : FAIL.

- [ ] **Step 3 : implémenter.**
  - Ordre : agents → liens → secrets → dossiers (configuration, données, état, ancien état) → lien de commande → app.
  - La suppression de l'app passe par `update.Target(exe)`. Sur macOS, elle supprime le bundle ; sur Linux, le fichier ; sur Windows, elle passe par la commande différée.
  - Avant de supprimer un dossier, déplacer les `.mkv` qu'il contient vers `config.FilmsDir()`. En cas de conflit de nom, suffixer avec « (2) ».

- [ ] **Step 4 : vérifier.**
  - Commandes : `CGO_ENABLED=0 go test ./internal/uninstall/ ./internal/deeplink/ ./internal/secrets/ ./internal/cli/`, puis `GOOS=windows CGO_ENABLED=0 go vet ./internal/...` et `GOOS=linux CGO_ENABLED=0 go vet ./internal/...`.
  - Attendu : PASS et vet propre.

- [ ] **Step 5 : commiter.** Message : `feat(désinstallation): retrait local complet, films gardés`.

### Task 5 : arrêter les téléchargements, puis `todown uninstall`

**Files:**
- Create: `internal/uninstall/host.go`, `host_test.go`
- Modify: `internal/client/client.go` (`Shutdown` exporté, construit sur `stopHost`)
- Modify: `internal/cli/main.go`, `internal/cli/launchd.go` (`uninstall` complet), plus l'aide de la commande

**Interfaces:**
- Consumes: `client.Client.Status`, `client.Client.Delete` (existants), `uninstall.Plan/Run` (Task 4).
- Produces:
  - `type Host interface { Status(ctx context.Context) (core.APIStatus, error); Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error); Shutdown(ctx context.Context) error }`
  - `func StopDownloads(ctx context.Context, h Host) error`. Elle supprime de todown tous les téléchargements non terminés (`core.Delete` garde les mkv et efface les fichiers bruts), attend qu'aucun ne soit en état `removing` (vérification chaque seconde, 2 min au plus), puis arrête l'hôte. Si un film est en conversion, elle renvoie l'erreur « Un film est en cours de conversion : réessaie dans quelques minutes. » sans rien retirer.
  - `func (c *Client) Shutdown(ctx context.Context) error`

- [ ] **Step 1 : écrire les tests qui échouent** dans `internal/uninstall/host_test.go`, avec un faux `Host`.
  - `TestStopDownloadsDeletesUnfinished` : un statut avec `dl` (downloading), `ok` (done) et `p` (paused) → `Delete` appelé avec `dl` et `p` seulement, puis `Shutdown` appelé.
  - `TestStopDownloadsWaitsForRemoval` : le statut montre `removing` deux fois, puis plus rien → `Shutdown` n'est appelé qu'après.
  - `TestStopDownloadsRefusesDuringConversion` : `Delete` renvoie `Errors` non vide → l'erreur contient `"conversion"` et `Shutdown` n'est pas appelé.

- [ ] **Step 2 : vérifier l'échec.** Commande : `CGO_ENABLED=0 go test ./internal/uninstall/`. Attendu : FAIL.

- [ ] **Step 3 : implémenter `StopDownloads`, `Client.Shutdown` et la commande.**
  - `todown uninstall` affiche `Plan`, puis la ligne « Tes films (.mkv) et leur dossier sont gardés. ».
  - Elle demande de taper `oui`, puis enchaîne `StopDownloads` (hôte joint via `client`, ignoré s'il ne tourne pas), puis `Run(os.Executable())`, et affiche chaque erreur.
  - Aide : `todown uninstall         désinstalle todown (garde les films)`.

- [ ] **Step 4 : vérifier.** Commande : `CGO_ENABLED=0 go test ./...`. Attendu : PASS.

- [ ] **Step 5 : commiter.** Message : `feat(désinstallation): arrêt des téléchargements et commande todown uninstall`.

### Task 6 : « Désinstaller todown… » dans les Réglages

**Files:**
- Modify: `desktop/settings.go` (`UninstallPlan`, `Uninstall`), `desktop/settings_test.go`
- Modify: `desktop/frontend/settings.html`, `settings.ts`, `style.css`, puis régénérer les bindings

**Interfaces:**
- Consumes: `uninstall.Plan`, `uninstall.StopDownloads`, `uninstall.Run`, le `autostarter` existant (`Disable`), et `quit` injecté (comme en Task 3).
- Produces:
  - `func (s *Setup) UninstallPlan() []string` : les libellés de `Plan`.
  - `func (s *Setup) Uninstall(ctx context.Context) error` : désactive l'ouverture à la connexion, appelle `StopDownloads` puis `Run`, et quitte l'app. Si `StopDownloads` échoue, rien n'est retiré et l'erreur est renvoyée.

- [ ] **Step 1 : écrire les tests qui échouent.**
  - `TestUninstallStopsOnConversion` : le faux hôte refuse → erreur, et ni `Run` ni `quit` ne sont appelés (`Run` est injecté comme champ `uninstallRun`).
  - `TestUninstallDisablesAutostartThenQuits` : le faux autostarter enregistre `Disable`, et `quit` est appelé en dernier.

- [ ] **Step 2 : vérifier l'échec.** Commande : `cd desktop && CGO_ENABLED=1 SDKROOT=… go test -run Uninstall .`. Attendu : FAIL.

- [ ] **Step 3 : implémenter.**
  - En bas des Réglages, une section « Désinstaller » avec un bouton rouge « Désinstaller todown… ».
  - Ce bouton ouvre une confirmation qui liste `UninstallPlan()` et affiche la ligne en gras « Tes films (.mkv) et leur dossier sont gardés. ».
  - Deux boutons : « Annuler » et « Désinstaller ». Pendant l'opération, le texte « Désinstallation… » s'affiche ; une erreur s'affiche sous les boutons.

- [ ] **Step 4 : vérifier.** Commandes : `cd desktop && CGO_ENABLED=1 SDKROOT=… go test .`, puis `cd desktop/frontend && npx tsc --noEmit && npm run build`. Attendu : PASS.

- [ ] **Step 5 : commiter.** Message : `feat(désinstallation): bouton dans les Réglages`.

### Task 7 : publier les versions

**Files:**
- Modify: `scripts/build.sh` (option `--release`)
- Create: `scripts/release.sh`
- Create: `docs/versions/0.1.0.md`
- Modify: `.gitignore` (`/build/`), puis retirer du suivi Git `build/todown.dmg`, `build/todown.dmg.zip` et `build/todown.exe` (les fichiers restent sur le disque)
- Modify: `CLAUDE.md` (sections Commandes et État)

**Interfaces:**
- Consumes: `VERSION` (`0.1.0`).
- Produces : `scripts/release.sh`, sans argument, qui publie la version de `VERSION`.

- [ ] **Step 1 : `build.sh --release`.**
  - La version est exactement le contenu de `VERSION`, sans `-dev.<horodatage>`.
  - Pas de `version.Fingerprint`, donc pas de recompilation au lancement.
  - Interdit avec `--install`.
  - Vérification : `scripts/build.sh --release`, puis `build/.tmp` absent, et `TODOWN_NO_MIGRATE=1 HOME=$(mktemp -d) …/todown.app/Contents/MacOS/todown version` (en montant le dmg) qui affiche `0.1.0`.

- [ ] **Step 2 : `scripts/release.sh`.** Il s'arrête avec un message en français :
  - si `git status --porcelain` n'est pas vide ;
  - si le tag `v$VERSION` existe en local ou sur `origin` ;
  - si `docs/versions/$VERSION.md` manque ;
  - si `gh auth status` échoue.

  Ensuite, il :
  - lance `build.sh --release` ;
  - calcule `SHA256SUMS` avec `shasum -a 256 todown.dmg todown.exe` dans `build/` ;
  - crée le tag `v$VERSION` ;
  - lance `gh release create v$VERSION build/todown.dmg build/todown.exe build/SHA256SUMS --title "todown $VERSION" --notes-file docs/versions/$VERSION.md`. `gh` pousse le tag ; le script le dit avant de commencer et demande `o/N`.

  Vérification : `bash -n scripts/release.sh`, puis, sur un arbre sale, le refus attendu.

- [ ] **Step 3 : `docs/versions/0.1.0.md`.**
  - Le texte s'adresse aux utilisateurs : ce que fait todown, plus la mise à jour depuis l'app et la désinstallation. Aucun détail interne.
  - Quelques lignes `- `, en français.

- [ ] **Step 4 : `.gitignore` et retrait des binaires.**
  - Ajouter `/build/` au `.gitignore`, puis lancer `git rm --cached build/todown.dmg build/todown.dmg.zip build/todown.exe`.
  - Dans `CLAUDE.md` : les fichiers à donner se trouvent sur la page Releases, `scripts/release.sh` publie, et seule une version publiée se met à jour depuis l'app.
  - Retirer la mention « Ils sont commités dans le dépôt ».

- [ ] **Step 5 : vérifier l'ensemble.**
  - Commandes : `CGO_ENABLED=0 go test ./...`, `gofmt -l .` (vide), `go vet ./...`, puis les tests desktop.
  - Attendu : tout passe.

- [ ] **Step 6 : commiter.** Message : `feat(versions): publication sur GitHub Releases, binaires hors du dépôt`. **Ne pas lancer `release.sh`** : Arthur publie lui-même la 0.1.0 après avoir rendu le dépôt public.
