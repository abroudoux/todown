# Ouvrir un .torrent — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** « Ouvrir avec todown » sur un .torrent mène au flux d'ajout habituel : film reconnu par ses métadonnées (y compris `.nfo`/`_meta.xml` du contenu), puis .mkv avec sous-titres, un par vidéo quand il y en a plusieurs.

**Architecture:** trois briques indépendantes — les moteurs savent choisir les fichiers voulus (`engine`), un lecteur de .torrent (`internal/torrentfile`), la reconnaissance du film (`internal/identify`) — puis le traitement multi-vidéos dans `core`, une session d'analyse côté hôte (`core` + `server` + `client`), l'intégration système (« Ouvrir avec ») et la fenêtre d'ajout.

**Tech Stack:** Go 1.26, anacrolix/torrent (moteur intégré), RPC Transmission, Wails v3 (TypeScript), API archive.org, Letterboxd, YTS.

**Spec:** `docs/superpowers/specs/2026-12-03-ouvrir-un-torrent-design.md`

## Global Constraints

- Go via gvm : `export PATH=$HOME/.gvm/gos/go1.26/bin:$PATH GOROOT=$HOME/.gvm/gos/go1.26`. Racine sans cgo : `CGO_ENABLED=0 go test ./...`, `gofmt -l .` vide, `go vet ./...`. App : `cd desktop && CGO_ENABLED=1 SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk go test .`.
- Logique en Go dans `internal/…` ; interface en français.
- Un test ne touche jamais au vrai HOME, au vrai Transmission, au réseau réel (httptest) ni au registre.
- Comportements gardés : pas de seed, envoi plafonné à 20 Ko/s dès l'ajout, fichiers bruts supprimés après le .mkv, téléchargement sur le disque de destination, 10 Go gardés libres, .mkv créé même sans sous-titres, quota OpenSubtitles = attente.
- Fichiers de métadonnées du contenu : extensions `.nfo`, `.xml`, `.txt`, taille < 1 Mo. Lecture interne limitée à 30 s.
- Vidéos retenues : extensions de `media.videoExts` (`.mp4 .mkv .avi .m4v .mov`), sans « sample » dans le nom (insensible à la casse), taille ≥ 10 % de la plus grosse.
- Identifiant IMDb : `tt` + 7 ou 8 chiffres. Page Letterboxd par IMDb : `https://letterboxd.com/imdb/<tt…>/`. API archive.org : `https://archive.org/metadata/<identifiant>`.
- Commits en français, conventionnels, terminés par `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Ne pas pousser.

## Review Focus

1. **Annuler / fermer la fenêtre pendant l'analyse** : le torrent d'analyse et ses fichiers disparaissent du moteur ; rien ne reste en file. Test : `TestCancelTorrentRemovesEverything` (Task 6).
2. **Aucune vidéo voulue avant « Télécharger »** : les gros fichiers restent non voulus pendant l'analyse. Test : `TestOpenTorrentWantsOnlyMetaFiles` (Task 6).
3. **Deux épisodes au nom nettoyé identique** : le second reçoit « (2) », aucun écrasement. Test : `TestEpisodeNamesNeverCollide` (Task 4).
4. **Torrent sans aucun indice** (nom sans année, pas de .nfo, pas archive.org) : la fenêtre propose le nom du torrent et le lien Letterboxd ; « Télécharger » marche. Test : `TestIdentifyNothingFound` (Task 3) et `TestStartTorrentWithoutFilm` (Task 6).
5. **Quota OpenSubtitles au milieu d'une série** : les .mkv faits restent, la reprise ne refait que les suivants. Test : `TestEpisodesResumeAfterQuota` (Task 4).

---

### Task 1 : choisir les fichiers téléchargés d'un torrent (deux moteurs)

**Files:** Modify `internal/engine/engine.go`, `embedded.go`, `transmission.go`, `internal/transmission/transmission.go`, `internal/engine/enginetest/enginetest.go`, `internal/core/helpers_test.go` (fakeEngine) ; Tests `internal/engine/embedded_test.go`, `internal/transmission/transmission_test.go`.

**Interfaces — Produces:**
- `type File struct { Index int; Path string; Size, Done int64 }` dans `engine` (Path relatif à la racine du torrent, ordre = ordre du metainfo).
- `Engine.Files(hash string) ([]File, error)`
- `Engine.SetWanted(hash string, wanted []int) error` : seuls ces index sont téléchargés ; les autres sont non voulus. `nil` = tous.
- `transmission.Client.Files(hash) ([]FileStat, error)` (`files` + `fileStats`), `transmission.Client.SetWanted(hash string, wanted, unwanted []int) error` (`torrent-set` `files-wanted`/`files-unwanted`).
- Moteur intégré : priorités de fichiers anacrolix (`File.SetPriority(PiecePriorityNone|Normal)`), au lieu de `DownloadAll()` quand une sélection existe ; la sélection est enregistrée dans le `record` (`Wanted []int json:"wanted,omitempty"`) et réappliquée au redémarrage.

- [ ] **Step 1 : tests qui échouent.** `TestEmbeddedSetWanted` (torrent local de 3 fichiers servi par un client anacrolix de test comme les tests existants : après `SetWanted(h, []int{1})`, seul le fichier 1 atteint `Done == Size`, les autres restent à 0 ; après redémarrage du moteur la sélection tient). `TestTransmissionSetWanted` (serveur RPC httptest : la requête `torrent-set` porte `files-wanted:[1]` et `files-unwanted:[0,2]`). `TestTransmissionFiles` (réponse `files`/`fileStats` → `[]File` avec Done = `bytesCompleted`).
- [ ] **Step 2 :** `CGO_ENABLED=0 go test ./internal/engine/ ./internal/transmission/` → FAIL.
- [ ] **Step 3 : implémenter** ; mettre à jour les faux moteurs (`enginetest`, `fakeEngine` de core) pour enregistrer `SetWanted` et renvoyer des `Files` configurables.
- [ ] **Step 4 :** `CGO_ENABLED=0 go test ./...` → PASS.
- [ ] **Step 5 : commit** `feat(moteurs): choisir les fichiers téléchargés d'un torrent`.

### Task 2 : lire un .torrent

**Files:** Create `internal/torrentfile/torrentfile.go`, `torrentfile_test.go`.

**Interfaces — Produces:**
- `type File struct { Index int; Path string; Size int64 }`
- `type Info struct { Hash, Name, Comment string; Announce []string; Files []File; Data []byte }` (Data = octets du .torrent)
- `func Read(path string) (Info, error)` ; `func Parse(data []byte) (Info, error)` (anacrolix `metainfo`, fichiers `padding` exclus de `Files` mais index conservés)
- `func Videos(i Info) []File` (règle des Global Constraints, triées par Path)
- `func MetaFiles(i Info) []File` (`.nfo/.xml/.txt` < 1 Mo)
- `func ArchiveOrgID(i Info) string` : `i.Name` si une annonce contient `archive.org` ou si un fichier finit par `_meta.xml`, sinon "".

- [ ] **Step 1 : tests qui échouent** avec des .torrent construits en test (`metainfo` + `bencode`) : `TestParseFanny` reproduit la forme de Fanny et Alexandre (4 `.mp4` de 1188/886/673/735 Mo, `__ia_thumb.jpg`, `_meta.sqlite`, `_meta.xml`, padding files, annonce `http://bt1.archive.org:6969/announce`) → 4 vidéos dans l'ordre des noms, `MetaFiles` = [`…_meta.xml`], `ArchiveOrgID` = le nom ; `TestVideosDropsSamplesAndSmall` (un `sample.mkv` et un `.mp4` < 10 % exclus) ; `TestParseSingleFile` (torrent à un seul fichier : `Files` a un élément, `Path` = nom).
- [ ] **Step 2 :** FAIL. **Step 3 :** implémenter. **Step 4 :** PASS (`CGO_ENABLED=0 go test ./internal/torrentfile/`).
- [ ] **Step 5 : commit** `feat(torrent): lecture d'un fichier .torrent`.

### Task 3 : reconnaître le film

**Files:** Create `internal/identify/identify.go`, `archive.go`, `text.go`, `identify_test.go`.

**Interfaces — Produces:**
- `type Guess struct { IMDbID, Title string; Year int; From string }` (`From` : "torrent", "archive.org", "contenu", "nom")
- `func FromText(s string) Guess` : IMDb (`tt\d{7,8}`, aussi dans `imdb.com/title/tt…`) ; dans un `_meta.xml` d'archive.org, `<title>`, `<year>` ou `<date>`, et `<external-identifier>urn:imdb:tt…`.
- `func FromName(name string) Guess` : titre et année d'un nom de release (`Titre.2001.1080p…`, `Titre (2001)`, tirets/underscores d'archive.org `fanny-and-alexander-…-1982_202511` → « Fanny And Alexander », 1982) ; les mots après l'année et les tags (`1080p`, `BluRay`, `x264`, `YTS`…) sont retirés.
- `func ArchiveOrg(ctx context.Context, hc *http.Client, id string) (Guess, error)` (`var ArchiveURL = "https://archive.org/metadata/"` remplaçable).
- `type Film struct { Title string; Year int; IMDbID, Poster, Letterboxd string }`
- `func Resolve(ctx context.Context, hc *http.Client, g Guess) (Film, bool)` : avec IMDb → `letterboxd.Fetch` de `https://letterboxd.com/imdb/<id>/` (`var LetterboxdIMDbURL` remplaçable) ; sans IMDb mais titre + année → `yts.New(hc).Find(title, year, "")` puis Letterboxd par l'IMDb trouvé ; `false` si rien.
- `func Best(gs ...Guess) Guess` : le premier avec IMDb, sinon le premier avec titre et année, sinon le premier non vide.

- [ ] **Step 1 : tests qui échouent.** `TestFromTextNfo` (un .nfo avec `https://www.imdb.com/title/tt0083922/` → IMDb `tt0083922`) ; `TestFromTextArchiveMeta` (un `_meta.xml` avec title/date/urn:imdb) ; `TestFromName` (table : `Fanny.and.Alexander.1982.1080p.BluRay.x264-YTS` → « Fanny and Alexander », 1982 ; `fanny-and-alexander-complete-tv-version-1982_202511` → titre contenant « Fanny And Alexander », 1982 ; `Nom sans année` → titre, 0) ; `TestArchiveOrg` (httptest servant un JSON `metadata` avec `title`, `date`, `external-identifier`) ; `TestResolveByIMDb` et `TestResolveByTitle` (httptest pour Letterboxd et YTS) ; `TestIdentifyNothingFound` (`Best()` de guesses vides → vide ; `Resolve` → false).
- [ ] **Step 2 :** FAIL. **Step 3 :** implémenter (réutiliser `letterboxd.Fetch`, `yts`). **Step 4 :** PASS.
- [ ] **Step 5 : commit** `feat(torrent): reconnaissance du film par les métadonnées`.

### Task 4 : plusieurs vidéos, un .mkv chacune

**Files:** Modify `internal/jobs/jobs.go` (champ), `internal/core/finish.go`, `internal/core/run.go`, `internal/opensubtitles` si besoin d'une recherche par empreinte seule ; Tests `internal/core/finish_test.go` (ou `run_test.go`).

**Interfaces — Produces:**
- `jobs.Job.Videos []string json:"videos,omitempty"` : chemins relatifs (dans le torrent) des vidéos à convertir ; vide = film seul (comportement actuel).
- `core.Film.Videos []string` transmis depuis le job.
- Avec `Videos` : sortie `OutDir/(Année) Titre/` (même `sanitize` que `filmName`) ; pour chaque vidéo, `<nom nettoyé>.mkv` où le nom nettoyé = nom de fichier sans extension, tags de release retirés (réutiliser la liste de tags de Task 3 si elle est exportée, sinon une petite fonction locale) ; collision → « (2) », « (3) ». Une vidéo dont le .mkv existe déjà est sautée (reprise). Sous-titres par empreinte seulement (`Query{MovieHash, Language}` sans IMDb ni titre) ; aucun résultat → pas de piste. `Finish` renvoie le dossier.
- Quota pendant la série : `*opensubtitles.QuotaError` arrête après les .mkv déjà faits ; le job attend comme aujourd'hui.

- [ ] **Step 1 : tests qui échouent** (faux OpenSubtitles et vidéos générées comme dans les tests existants, sinon `t.Skip` si ffmpeg absent, comme `media_test.go`) : `TestFinishEpisodesMakesOneMkvEach` (3 vidéos → dossier `(1982) Fanny och Alexander` avec 3 .mkv) ; `TestEpisodeNamesNeverCollide` (deux vidéos `Ep 1 [1080p].mp4` et `Ep 1 [720p].mp4` → `Ep 1.mkv` et `Ep 1 (2).mkv`) ; `TestEpisodesResumeAfterQuota` (quota à la 2ᵉ vidéo → 1 .mkv, erreur quota ; second appel → 3 .mkv, la 1ʳᵉ n'est pas refaite) ; `TestEpisodeSubtitlesByHashOnly` (la requête de sous-titres d'un épisode n'a ni IMDb ni titre).
- [ ] **Step 2 :** FAIL. **Step 3 :** implémenter. **Step 4 :** `CGO_ENABLED=0 go test ./...` PASS.
- [ ] **Step 5 : commit** `feat(torrent): un .mkv par vidéo pour un torrent à plusieurs vidéos`.

### Task 5 : « Ouvrir avec todown » sur les 3 systèmes

**Files:** Modify `desktop/build/darwin/Info.plist`, `desktop/main.go`, `desktop/links.go`, `internal/deeplink/deeplink.go` (+ `register_windows.go`, `register_linux.go`, `register.go`), `internal/uninstall` (retrait de l'association Windows) ; Tests `internal/deeplink/*_test.go`, `desktop/links_test.go`, `desktop/cliargs_test.go`.

**Interfaces — Produces:**
- `deeplink.FindTorrent(args []string) string` : premier argument qui est un fichier existant finissant par `.torrent` (insensible à la casse), chemin absolu ; "" sinon.
- Le `linkInbox` du desktop accepte aussi un chemin .torrent : `TakeLink()` renvoie soit un lien Letterboxd soit un chemin `.torrent` (le front distingue par le suffixe). Un .torrent en argument ne doit pas partir vers la ligne de commande (`cliArgs` l'ignore).
- macOS : `CFBundleDocumentTypes` (extension `torrent`, `CFBundleTypeRole` Viewer, `LSHandlerRank` Alternate, `LSItemContentTypes` `org.bittorrent.torrent`) ; événement Wails d'ouverture de fichier (`events.Common.ApplicationOpenedWithFile` ou équivalent Wails v3.1.0 — vérifier le nom exact dans le module Wails) → `links.put(path)`.
- Windows : `HKCU\Software\Classes\.torrent\OpenWithProgids` valeur `todown.torrent` (chaîne vide) ; `HKCU\Software\Classes\todown.torrent\shell\open\command` = `"<exe>" "%1"` ; ne pas toucher à la valeur par défaut de `.torrent`. Retiré par `deeplink.Unregister` (donc par la désinstallation).
- Linux : `MimeType=x-scheme-handler/todown;application/x-bittorrent;` et `Exec=… %u` reste valable pour un chemin (`%u` accepte les fichiers) ; pas de `xdg-mime default` pour les .torrent.

- [ ] **Step 1 : tests qui échouent.** `TestFindTorrent` (fichier temporaire `Film.torrent` trouvé ; `Film.txt` et chemin inexistant ignorés) ; `TestWindowsEntriesDeclareTorrent` (les entrées de registre générées contiennent `OpenWithProgids` et la commande `"<exe>" "%1"`, sans valeur par défaut sur `.torrent`) ; `TestDesktopEntryDeclaresTorrent` ; `TestCliArgsIgnoresTorrentPath` ; `TestInboxTakesTorrentPath`.
- [ ] **Step 2 :** FAIL. **Step 3 :** implémenter. **Step 4 :** racine et desktop PASS, `GOOS=windows`/`linux` vet propres.
- [ ] **Step 5 : commit** `feat(torrent): « Ouvrir avec todown » pour les fichiers .torrent`.

### Task 6 : la session d'analyse côté hôte

**Files:** Create `internal/core/torrent.go`, `torrent_test.go` ; Modify `internal/core/api.go`, `internal/server/server.go`, `internal/client/client.go` (+ tests).

**Interfaces — Consumes:** Tasks 1–4. **Produces:**
- `core.APITorrentPreview { Hash, Name string; Size int64; Videos []string; Film *APIFilm; Searching bool; Note string }` (`Film` réutilise `APIFilm` : titre, année, IMDb, affiche ; `Searching` vrai tant que la lecture du contenu n'est pas finie ; `Note` : « Film reconnu grâce à … » ou « Film non reconnu : colle son lien Letterboxd »).
- `func (c *Core) OpenTorrent(ctx context.Context, path string) (APITorrentPreview, error)` : lit le .torrent, garde ses octets dans le dossier d'état (`torrents/<hash>.torrent`), l'ajoute au moteur dans `paths.DownloadsDir()` avec plafond d'envoi et `SetWanted(MetaFiles)` (ou aucun fichier si vide), calcule `Best(FromText(comment+name), ArchiveOrg, FromName(name), FromName(plus grosse vidéo))`, lance en arrière-plan la lecture des `MetaFiles` (attend `Done == Size` via `Files`, 30 s max, lit le fichier, `FromText`) ; aucun job n'est créé.
- `func (c *Core) TorrentPreview(hash string) (APITorrentPreview, error)` : l'état courant (pour l'interface, interrogé chaque seconde).
- `func (c *Core) StartTorrent(hash, outDir, letterboxd string) (APIJob, error)` : film = celui du lien Letterboxd s'il est donné, sinon le meilleur reconnu, sinon titre = nom du torrent ; si `outDir` est sur un autre disque que `DownloadsDir()`, retire le torrent d'analyse et le rajoute avec `downloadsDir(outDir)` ; `SetWanted(Videos)` ; crée le job (`Videos` rempli si plus d'une vidéo, `InEngine` vrai), lève la pause générale comme `Start`, vérifie la place disque (10 Go) comme les imports de liste.
- `func (c *Core) CancelTorrent(hash string) error` : retire du moteur avec les données, oublie la session et le .torrent gardé.
- Routes : `POST /torrent/open {path}`, `GET /torrent/preview?hash=`, `POST /torrent/start {hash, out_dir, letterboxd}`, `POST /torrent/cancel {hash}` ; méthodes client du même nom.

- [ ] **Step 1 : tests qui échouent** (fakeEngine, httptest pour archive.org/Letterboxd/YTS, .torrent construit comme en Task 2) : `TestOpenTorrentWantsOnlyMetaFiles` ; `TestOpenTorrentRecognizesArchiveOrg` (Film rempli depuis l'API) ; `TestPreviewUpdatesFromNfo` (après que le faux moteur marque le .nfo complet et que le fichier existe sur disque avec un IMDb, `TorrentPreview` donne ce film et `Searching` faux) ; `TestStartTorrentWantsVideosAndQueues` (job créé avec `Videos`, `SetWanted` des vidéos, pause générale levée) ; `TestStartTorrentWithoutFilm` ; `TestStartTorrentOtherDiskReAdds` (avec un `paths.SameDisk` remplaçable) ; `TestCancelTorrentRemovesEverything` ; tests serveur/client des 4 routes.
- [ ] **Step 2 :** FAIL. **Step 3 :** implémenter. **Step 4 :** `CGO_ENABLED=0 go test ./...` PASS.
- [ ] **Step 5 : commit** `feat(torrent): analyse d'un .torrent et ajout à la file`.

### Task 7 : la fenêtre d'ajout pour un .torrent

**Files:** Modify `desktop/todown.go` (+ tests), `desktop/frontend/main.ts`, `index.html`, `style.css` ; régénérer les bindings.

**Interfaces — Consumes:** Task 5 (`TakeLink` peut rendre un chemin .torrent), Task 6 (client). **Produces:** méthodes du service `Todown` : `OpenTorrent(ctx, path) (TorrentPreview, error)`, `TorrentPreview(ctx, hash) (TorrentPreview, error)`, `StartTorrent(ctx, hash, outDir, letterboxd string) error`, `CancelTorrent(ctx, hash) error` ; `TorrentPreview` = vue prête à afficher (titre, année, affiche, taille lisible « 3,5 Go », liste des vidéos, `Searching`, `Note`).

- [ ] **Step 1 : tests Go qui échouent** (`desktop/todown_test.go`, faux hôte) : `TestOpenTorrentView` (taille lisible, vidéos listées, note) ; `TestStartTorrentPassesLetterboxdOverride`.
- [ ] **Step 2 :** FAIL. **Step 3 : implémenter.** Front : quand `TakeLink()` (ou l'événement de lien) rend un chemin `.torrent`, ouvrir la feuille d'ajout en mode torrent : affiche/titre/année (ou nom du torrent), « Recherche d'informations dans le torrent… » tant que `Searching`, interrogation de `TorrentPreview` chaque seconde jusqu'à `Searching` faux, la note, la liste des vidéos quand il y en a plusieurs (« 4 vidéos : un .mkv chacune, dans un dossier »), le champ « Ce n'est pas le bon film ? Colle le lien Letterboxd », le choix du dossier existant, « Télécharger » → `StartTorrent`, « Annuler »/fermeture → `CancelTorrent`.
- [ ] **Step 4 :** desktop `go test .`, `npx tsc --noEmit`, `npm run build` (Node `/opt/homebrew/bin` en premier) PASS.
- [ ] **Step 5 : commit** `feat(torrent): fenêtre d'ajout d'un .torrent`.
