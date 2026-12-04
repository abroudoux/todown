# Internet Archive Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When YTS has nothing for a Letterboxd film, find it on archive.org and download it through the usual flow (versions in the add sheet, list imports, CLI), automatically when the match is sure, proposed otherwise, never below 480p.

**Architecture:** A new package `internal/archive` searches archive.org, reads item metadata, picks the video files and says whether a match is sure. `internal/core` shows archive.org items as versions (key `ia:<identifier>`), starts them as a torrent with only the chosen files wanted (the job carries `Videos` and `Wanted`), and falls back to archive.org in list imports. The desktop sheet and « Non téléchargés » use it; the CLI downloads sure items only.

**Tech Stack:** Go 1.26 (root module without cgo), Wails v3 desktop (`desktop/`, TypeScript frontend), archive.org public APIs (no key).

**Spec:** `docs/superpowers/specs/2026-12-04-internet-archive-design.md`

## Global Constraints

- Toolchain: `export PATH=$HOME/.gvm/gos/go1.26/bin:$HOME/go/bin:/opt/homebrew/bin:$PATH GOROOT=$HOME/.gvm/gos/go1.26`. Root: `CGO_ENABLED=0 go test ./...`, `gofmt -l .` empty, `go vet ./...`. Desktop: `cd desktop && CGO_ENABLED=1 SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk go test .`. Bindings: `cd desktop && wails3 generate bindings` with the gvm Go first on PATH. Frontend: `cd desktop/frontend && npx tsc --noEmit && npm run build` (Homebrew node).
- Never run a binary against the real HOME without `TODOWN_NO_MIGRATE=1`. Tests never reach the network: archive.org, Letterboxd and YTS are faked (`httptest` or the core `newWeb` helper).
- All logic in Go; UI texts and user messages in French.
- archive.org is queried only when YTS has no film or no version for it.
- Never below 480p: an item with no video at least 480 pixels high is neither proposed nor downloaded.
- Automatic only when title, year and duration all match; otherwise proposed. Without a Letterboxd runtime: proposed.
- Unchanged todown rules: no seeding, upload capped (`c.UploadKBps`), raw files on the destination disk (`downloadsDir(outDir)`), 10 GB kept free, no subtitles found → .mkv anyway, OpenSubtitles quota → wait.
- HTTP User-Agent `todown/<version.Version>`, nothing personal in requests.
- Copy (exact): reason in a list `Trouvé sur Internet Archive, à vérifier`; sheet note `Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film`; version source label `Internet Archive`; missing-row button `Vérifier et ajouter`.

## Review Focus

1. archive.org slow or down while adding a film: the sheet shows the usual « pas sur YTS » answer within the search budget (15 s), never hangs. → Task 4 test `TestResolveArchiveDownIsNotFound`.
2. An item whose derivative is bigger than its original (Nosferatu: .ogv 427 MB, original .mp4 244 MB): the .mkv is made from the chosen original, not the biggest file. → Task 3 test `TestFinishUsesTheChosenVideo`.
3. A host that re-adds a queued archive job (CLI added it, or engine switch) must want only the chosen files, not the whole item. → Task 3 test `TestReAddAppliesWanted`.
4. Item titles carry noise (`Nosferatu A Symphony Of Horror 1922 ★★★★ [1:29:33]`, accents, « The »): cleaning must still match the Letterboxd title. → Task 2 test `TestCleanTitle`.
5. Archive file names with sub-folders or accents must map to the right torrent file index. → Task 4 test `TestStartArchiveMapsNestedNames`.

---

### Task 1: Letterboxd runtime and original title

**Files:**
- Modify: `internal/letterboxd/letterboxd.go` (`Film`, `Parse`)
- Test: `internal/letterboxd/letterboxd_test.go` (create)

**Interfaces:**
- Produces: `letterboxd.Film.Runtime int` (minutes, 0 unknown), `letterboxd.Film.OriginalTitle string` ("" when the page has none).

- [ ] **Step 1: Write the failing tests** `TestParseRuntime` (page fragment `<p class="text-link text-footer">\n 157&nbsp;mins &nbsp;` → `Runtime == 157`; no footer → 0) and `TestParseOriginalTitle` (`<h2 class="originalname"><em class="quoted-creative-work-title">Fanny och Alexander</em></h2>` → `"Fanny och Alexander"`; absent → ""), both on a page that also has the existing `og:title` meta so `Parse` succeeds.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/letterboxd/ -run 'TestParse(Runtime|OriginalTitle)'` — Expected: FAIL (unknown fields).
- [ ] **Step 3: Implement** two regexps in `letterboxd.go` (`(\d+)&nbsp;mins`, and `class="originalname"[^>]*>(?:<[^>]+>)*([^<]+)`), filled in `Parse`; HTML entities unescaped with `html.UnescapeString`.
- [ ] **Step 4: Run** the same command — Expected: PASS. Then `CGO_ENABLED=0 go test ./internal/letterboxd/` — PASS.
- [ ] **Step 5: Commit** `feat(letterboxd): durée et titre original du film`

### Task 2: `internal/archive` — search, files, match

**Files:**
- Create: `internal/archive/archive.go`, `internal/archive/archive_test.go`

**Interfaces:**
- Produces:
  - `var BaseURL = "https://archive.org"` (tests replace it).
  - `type File struct { Name, Source, Format string; Height int; Length float64; Size int64 }` (`Length` in seconds; metadata values arrive as strings).
  - `type Item struct { ID, Title string; Year int; Downloads int; Files []File }`
  - `type Want struct { Title, OriginalTitle string; Year, Runtime int }` (Runtime in minutes)
  - `type Candidate struct { Item Item; Videos []File; Height int; Size int64; Sure bool }` (`Height` = smallest height among Videos, `Size` = sum)
  - `func Find(ctx context.Context, hc *http.Client, w Want) ([]Candidate, error)` — at most 3, best first.
  - `func Load(ctx context.Context, hc *http.Client, id string, w Want) (Candidate, error)` — one item by identifier, same selection (used by « Télécharger »; error when it has no video ≥ 480p).
  - `func Videos(it Item) []File`, `func CleanTitle(s string) string`, `func TorrentURL(id string) string` (`<BaseURL>/download/<id>/<id>_archive.torrent`), `func PageURL(id string) string` (`<BaseURL>/details/<id>`).
  - `const MinHeight = 480`, `const RuntimeSlack = 5` (minutes), `const SearchRows = 10`, `const MaxCandidates = 3`.

- [ ] **Step 1: Write the failing tests**
  - `TestVideosOriginalsAtLeast480`: item with original `a.mp4` 720p and derivative `a.ogv` 300p → `[a.mp4]`; item with only a 360p original → empty.
  - `TestVideosDerivativeWhenNoOriginal`: no original video, derivatives 480p and 720p → only the 720p one.
  - `TestVideosDropsSameLengthDuplicates`: originals `f.mkv` 1080p and `f.mp4` 720p, lengths 5514.0 and 5530.0 (within 1 %) → `[f.mkv]`.
  - `TestVideosEpisodes`: Fanny-like item, 4 originals 720p of distinct lengths → 4 files sorted by name.
  - `TestCleanTitle`: `"Nosferatu A Symphony Of Horror 1922 ★★★★ [1:29:33]"` → `"nosferatu a symphony of horror"`; `"Fanny and Alexander (Complete TV Version) (1982)"` → `"fanny and alexander complete tv version"`; `"Les Enfants du paradis"` → `"les enfants du paradis"`; `"L'Atalante"` equals `CleanTitle("L’Atalante")`.
  - `TestFindSureNeedsTitleYearAndRuntime` (httptest server serving `/advancedsearch.php` and `/metadata/<id>`): title + year + runtime 89 min vs video length 5373 s → `Sure`; runtime 120 → not sure; `Want.Runtime == 0` → not sure; matching `OriginalTitle` instead of `Title` → sure.
  - `TestFindOrderAndLimit`: 5 valid items → 3 returned, tallest first, then most downloaded; items below 480p absent.
  - `TestFindRequest`: the search query contains `title:(`, `year:1922`, `mediatype:movies`; the User-Agent starts with `todown/`.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/archive/` — Expected: FAIL (package missing).
- [ ] **Step 3: Implement.** Search: `GET <BaseURL>/advancedsearch.php` with `q=title:(<title>) AND year:<year> AND mediatype:movies`, `fl[]=identifier,title,year,downloads`, `sort[]=downloads desc`, `rows=SearchRows`, `output=json`. Metadata: `GET <BaseURL>/metadata/<id>`, numbers parsed from strings, a missing field = 0. Video files: name ending `.mp4 .mkv .avi .mov .m4v .mpeg .mpg .ogv .webm`. `Videos` per the spec rule (originals ≥ MinHeight; derivatives only when no original video, tallest one; same length within 1 % → keep tallest; sorted by name). Sure: `CleanTitle(item.Title)` equals `CleanTitle(w.Title)` or `CleanTitle(w.OriginalTitle)`, item year == `w.Year`, `w.Runtime > 0` and `|sum(Length)/60 − Runtime| ≤ RuntimeSlack`. `CleanTitle`: lower-case, typographic apostrophes → `'`, drop bracketed parts, star characters, a trailing 4-digit year and `h:mm:ss` durations, punctuation → space, collapse spaces. Metadata of the hits read one after the other, stopping when `ctx` is done.
- [ ] **Step 4: Run** `CGO_ENABLED=0 go test ./internal/archive/ && go vet ./internal/archive/` — Expected: PASS.
- [ ] **Step 5: Commit** `feat(archive): recherche d'un film sur Internet Archive`

### Task 3: Jobs keep their chosen files

**Files:**
- Modify: `internal/jobs/jobs.go` (`Job`), `internal/core/run.go` (re-add after `addSource`), `internal/core/finish.go` (`Finish`), `internal/core/torrent.go` (`StartTorrent` sets `Wanted`)
- Test: `internal/core/finish_test.go`, `internal/core/run_test.go` (existing files; add tests)

**Interfaces:**
- Produces: `jobs.Job.Wanted []int` (`json:"wanted,omitempty"`): torrent file indexes to download, empty = all. `Finish` rule: `len(f.Videos) == 1` → one film made from `filepath.Join(f.Source, f.Videos[0])` (or `f.Source` when it is a file); `len(f.Videos) > 1` → episodes as today.

- [ ] **Step 1: Write the failing tests**
  - `TestFinishUsesTheChosenVideo`: source folder with `big.ogv` (bigger) and `film.mp4`, `Film{Videos: []string{"film.mp4"}}` → the remux input is `film.mp4` and the output is `(Year) Title - <durée>.mkv` in `OutDir` (not a sub-folder). Use the remux/probe fakes the existing finish tests use.
  - `TestReAddAppliesWanted`: a pending job with `Wanted: []int{2}` and `InEngine: false`, host tick → fake engine `wanted[hash] == []int{2}` after the add.
  - In the existing `TestStartTorrentWantsVideosAndQueues`, assert `jobOf(h).Wanted == []int{0, 1}`.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/core/ -run 'TestFinishUsesTheChosenVideo|TestReAddAppliesWanted|TestStartTorrentWantsVideosAndQueues'` — Expected: FAIL.
- [ ] **Step 3: Implement** the field; in `run.go`, after a successful `addSource`, `c.eng.SetWanted(hash, j.Wanted)` when `len(j.Wanted) > 0` (an error fails the job like an add error); `Finish` branch as above; `StartTorrent` stores the wanted indexes in `j.Wanted`.
- [ ] **Step 4: Run** `CGO_ENABLED=0 go test ./internal/core/ ./internal/jobs/` — Expected: PASS.
- [ ] **Step 5: Commit** `feat(jobs): fichiers voulus gardés avec le film, vidéo choisie utilisée`

### Task 4: Core — archive.org versions and « Télécharger »

**Files:**
- Create: `internal/core/archive.go`, `internal/core/archive_test.go`
- Modify: `internal/core/api.go` (`APITorrent`, `APIFilm`), `internal/core/add.go` (`resolveFilm`, `AddTo`)

**Interfaces:**
- Consumes: Task 1 `Film.Runtime/OriginalTitle`; Task 2 `archive.Find/Load/TorrentURL/PageURL`; Task 3 `Job.Wanted`, `Job.Videos`.
- Produces:
  - `APITorrent` gains `Origin string json:"origin"` (`"yts"` or `"archive"`), `Page string json:"page,omitempty"`, `Note string json:"note,omitempty"`, `Sure bool json:"sure,omitempty"`. Archive versions: `Hash = "ia:" + identifier`, `Quality = "<height>p"`, `Size` human-readable like YTS sizes, `Seeds 0`.
  - `APIFilm.Default`: the sure archive version when there is one, else "" (a proposed version is never the default).
  - `const ArchivePrefix = "ia:"`; `const archiveBudget = 15 * time.Second`.
  - `func (c *Core) archiveVersions(film letterboxd.Film) []APITorrent`
  - `func (c *Core) startArchive(film letterboxd.Film, id, outDir string) (APIJob, error)`
  - `func wantOf(f letterboxd.Film) archive.Want`

- [ ] **Step 1: Write the failing tests** (use `newWeb`; set `archive.BaseURL = "https://archive.test"` in a helper with cleanup)
  - `TestResolveFallsBackToArchive`: YTS empty, one sure item → `APIFilm.Torrents` has one entry `Origin "archive"`, `Hash "ia:<id>"`, `Sure`, `Page "https://archive.test/details/<id>"`, and `Default == "ia:<id>"`.
  - `TestResolveProposedIsNotDefault`: title-only match → `Note == "Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film"`, `Default == ""`.
  - `TestResolveYTSFirst`: YTS has versions → no request to `archive.test`.
  - `TestResolveArchiveDownIsNotFound`: archive.test search held past `archiveBudget` (gate in `newWeb`, budget shortened through a package var in the test) → the error is YTS's not-found error, returned before the gate opens.
  - `TestStartArchiveWantsOnlyChosenFiles`: `AddTo(link, "ia:<id>", out)` with an item holding original `film.mp4` + derivative `film.ogv` and a served `_archive.torrent` listing both plus `<id>_meta.xml` → job `Videos == ["film.mp4"]`, `Wanted == [index of film.mp4]`, `Title/Year/IMDbID` from Letterboxd, `DownloadDir == downloadsDir(out)`, fake engine wanted set and upload limit set, `.torrent` kept in the state folder until the engine has it (same as YTS).
  - `TestStartArchiveMapsNestedNames`: archive file `Disc 1/Épisode 1.mp4` maps to the torrent file `Disc 1/Épisode 1.mp4` index.
  - `TestStartArchiveRefusesBelow480`: item with only a 360p original → error, no job.
  - `TestStartArchiveNeedsRoom`: not enough free space (existing `minFree` test pattern) → error, no job.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/core/ -run 'Archive'` — Expected: FAIL.
- [ ] **Step 3: Implement.** `resolveFilm`: when `lookup` fails with `yts.ErrNotFound` or YTS has no torrent, call `archiveVersions` (context with `archiveBudget`); none → return the YTS error as today. `AddTo`: a hash with `ArchivePrefix` → `startArchive`. `startArchive`: `archive.Load`, fetch `TorrentURL` with `c.HTTP`, `torrentfile.Parse`, map each chosen `File.Name` to the torrent file whose `Path` equals it (error naming the file when absent), room check as in `StartTorrent`, `saveTorrent`, job with `Videos` (always, even one), `Wanted`, `Size`, then the same engine path as `addTorrent` (add metainfo, `SetWanted`, `afterAdd`, `jobs.Add`, `dropSource`, `c.wake()`), lifting the global pause like `Start`.
- [ ] **Step 4: Run** `CGO_ENABLED=0 go test ./internal/core/ && go vet ./internal/core/` — Expected: PASS.
- [ ] **Step 5: Commit** `feat(core): versions Internet Archive quand YTS n'a rien`

### Task 5: Lists — automatic start, « à vérifier », add from « Non téléchargés »

**Files:**
- Modify: `internal/lists/lists.go` (`Missing`), `internal/core/lists.go` (`candidate`, `lookupFilm`, the start loop), `internal/server/server.go`, `internal/client/client.go`
- Test: `internal/core/lists_test.go`, `internal/server/server_test.go`

**Interfaces:**
- Consumes: Task 4 `archiveVersions`/`startArchive`, `ArchivePrefix`.
- Produces:
  - `lists.Missing` gains `Film string json:"film,omitempty"` (Letterboxd film link), `Dir string json:"dir,omitempty"` (the list folder), `Archive string json:"archive,omitempty"` (`"ia:<id>"` of the proposed item).
  - `candidate` gains `archive string` (`"ia:<id>"`); the start loop calls `startArchive` for it, with its size from the candidate.
  - `func (c *Core) AddMissing(id, hash string) (APIJob, error)` — id = `missingID` (`<list URL>/<slug>`); starts `AddTo(m.Film, hash, m.Dir)` and removes the entry on success.
  - Route `POST /missing-add {id, hash}` → `APIJob`; `func (c *Client) AddMissing(ctx context.Context, id, hash string) (core.APIJob, error)`.

- [ ] **Step 1: Write the failing tests**
  - `TestImportListArchiveSureStarts`: a list film absent from YTS with a sure item → started in the list folder, not in Missing.
  - `TestImportListArchiveProposedIsMissing`: title-only match → Missing entry with `Reason "Trouvé sur Internet Archive, à vérifier"`, `Archive "ia:<id>"`, `Dir` = list folder, `Film` = the film's Letterboxd link.
  - `TestImportListNoArchiveKeepsReason`: nothing on archive.org → reason stays `pas sur YTS`.
  - `TestAddMissingStartsInListDirAndForgets`: `AddMissing(id, "ia:<id>")` → job `OutDir` = list folder; `Missing()` no longer has the entry; unknown id → error.
  - Server: `POST /missing-add` round-trip through the client.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/core/ ./internal/server/ -run 'Archive|AddMissing'` — Expected: FAIL.
- [ ] **Step 3: Implement** per the interfaces; the archive lookup in `lookupFilm` only on `yts.ErrNotFound` or no torrent, with `archiveBudget`.
- [ ] **Step 4: Run** `CGO_ENABLED=0 go test ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `feat(listes): films trouvés sur Internet Archive`

### Task 6: Command line

**Files:**
- Modify: `internal/cli/main.go` (`download`)
- Test: `internal/cli/archive_test.go` (create)

**Interfaces:**
- Consumes: Task 2 `archive.Find`, `PageURL`; Task 4 `core.ArchivePrefix`; `client.Add` unchanged (hash `ia:<id>`).
- Produces: `func archiveChoice(cands []archive.Candidate) (hash string, msg string, err error)` — sure first candidate → `("ia:<id>", "✓ Internet Archive <height>p (<size>)", nil)`; proposed only → error `trouvé sur Internet Archive, à vérifier dans l'app : <PageURL>`; none → `yts.ErrNotFound`.

- [ ] **Step 1: Write the failing test** `TestArchiveChoice` covering the three cases with the exact texts above.
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/cli/ -run TestArchiveChoice` — Expected: FAIL.
- [ ] **Step 3: Implement** `archiveChoice` and use it in `download` when `api.Find` returns `yts.ErrNotFound`: `--quality` ignored for archive.org; `--no-start` prints the `.torrent` link (`TorrentURL`) instead of a magnet.
- [ ] **Step 4: Run** `CGO_ENABLED=0 go test ./internal/cli/ && CGO_ENABLED=0 go build ./cmd/todown` — Expected: PASS.
- [ ] **Step 5: Commit** `feat(cli): Internet Archive quand YTS n'a rien`

### Task 7: Desktop — add sheet and « Non téléchargés »

**Files:**
- Modify: `desktop/todown.go` (`Version`, `Resolve`, new `AddMissing`), `desktop/view.go` (`MissingFilm`, `missingView`), `desktop/frontend/main.ts`, `desktop/frontend/index.html`, `desktop/frontend/style.css`, bindings (regenerated)
- Test: `desktop/todown_test.go`, `desktop/view_test.go`

**Interfaces:**
- Consumes: Task 4 `APITorrent.Origin/Page/Note/Sure`, `APIFilm.Default`; Task 5 `Missing.Archive`, `client.AddMissing`.
- Produces:
  - `Version` gains `Page string json:"page"` and `Note string json:"note"`; archive versions have `Source "Internet Archive"`, `Seeds ""`.
  - `Resolve`: `Selected` = `f.Default` only; the existing « last version when no default » fallback applies to YTS versions only (a proposed archive version is never pre-selected, « Télécharger » stays disabled until one is picked).
  - `MissingFilm` gains `CanAdd bool json:"can_add"` and `Link string json:"link"` (the Letterboxd film link) when `Archive != ""`.
  - `func (s *Todown) AddMissing(ctx context.Context, id, hash string) error`.
- [ ] **Step 1: Write the failing tests**
  - `TestResolveArchiveVersions` (fake host as in existing desktop tests): sure version selected; proposed version not selected, `Note` copied, `Source "Internet Archive"`.
  - `TestMissingViewArchiveCanAdd`: a Missing with `Archive` → `CanAdd`, `Link`; without → not.
- [ ] **Step 2: Run** the desktop test command with `-run 'TestResolveArchiveVersions|TestMissingViewArchiveCanAdd'` — Expected: FAIL.
- [ ] **Step 3: Implement** the Go side, regenerate bindings, then the frontend: a version row with a note shows it under the table (muted line) with a link opening `page` via `Browser.OpenURL`; a missing row with `can_add` gets a `Vérifier et ajouter` button that opens the add sheet on `link` and remembers the missing id, so « Télécharger » calls `Todown.AddMissing(id, version)` instead of `Todown.Add`, then refreshes the missing list.
- [ ] **Step 4: Run** desktop tests, `npx tsc --noEmit`, `npm run build`, and `GOOS=windows CGO_ENABLED=0 go build -o /dev/null .` in `desktop/` — Expected: all pass.
- [ ] **Step 5: Commit** `feat(app): versions Internet Archive dans la fenêtre d'ajout et « Non téléchargés »`
