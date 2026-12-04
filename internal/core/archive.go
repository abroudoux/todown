package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/torrentfile"
	"github.com/abroudoux/todown/internal/version"
)

// ArchivePrefix starts the hash of an Internet Archive version, followed by
// the item identifier: its info hash is known only once its .torrent is read.
const ArchivePrefix = "ia:"

// archiveBudget bounds the search on archive.org: the add sheet does not wait
// longer. A variable for the tests.
var archiveBudget = 15 * time.Second

// archiveStartWait bounds the reading of the item and its .torrent when the
// user asks for an archive.org version.
const archiveStartWait = time.Minute

// archiveNote is shown with an item found by its title only.
const archiveNote = "Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film"

// wantOf is what archive.org is searched for to find film.
func wantOf(f letterboxd.Film) archive.Want {
	return archive.Want{Title: f.Title, OriginalTitle: f.OriginalTitle, Year: f.Year, Runtime: f.Runtime}
}

// archiveVersions are the archive.org items found for film (none when the
// search fails or takes longer than archiveBudget), best first.
func (c *Core) archiveVersions(film letterboxd.Film) []APITorrent {
	ctx, cancel := context.WithTimeout(context.Background(), archiveBudget)
	defer cancel()
	found, err := archive.Find(ctx, c.HTTP, wantOf(film))
	if err != nil {
		c.logf("%s (%d): recherche sur archive.org : %v", film.Title, film.Year, err)
		return nil
	}
	vs := make([]APITorrent, 0, len(found))
	for _, cd := range found {
		v := APITorrent{
			Hash: ArchivePrefix + cd.Item.ID, Quality: strconv.Itoa(cd.Height) + "p", Size: humanSize(cd.Size),
			Origin: "archive", Page: archive.PageURL(cd.Item.ID), Sure: cd.Sure,
		}
		if !cd.Sure {
			v.Note = archiveNote
		}
		vs = append(vs, v)
	}
	return vs
}

// humanSize writes n bytes like YTS sizes: "1.40 GB", "850.00 MB".
func humanSize(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
}

// startArchive downloads the archive.org item id as film into outDir (""
// = the films folder): its .torrent, with only the videos chosen in the item
// wanted, then the end of an opened .torrent (one .mkv per video). Like
// Start, it ends the global pause.
func (c *Core) startArchive(film letterboxd.Film, id, outDir string) (APIJob, error) {
	return c.startArchiveCtx(context.Background(), film, id, outDir)
}

// startArchiveCtx is startArchive stopped with ctx (a list import that
// stops).
func (c *Core) startArchiveCtx(ctx context.Context, film letterboxd.Film, id, outDir string) (APIJob, error) {
	if outDir == "" {
		outDir = c.filmsDir()
	}
	ctx, cancel := context.WithTimeout(ctx, archiveStartWait)
	defer cancel()
	cd, err := archive.Load(ctx, c.HTTP, id, wantOf(film))
	if err != nil {
		return APIJob{}, err
	}
	data, err := fetchArchiveTorrent(ctx, c.HTTP, id)
	if err != nil {
		return APIJob{}, err
	}
	info, err := torrentfile.Parse(data)
	if err != nil {
		return APIJob{}, fmt.Errorf("torrent archive.org illisible : %w", err)
	}
	hash := strings.ToLower(info.Hash)
	if j := jobOf(hash); j.Hash != "" {
		return APIJob{}, fmt.Errorf("%s est déjà dans la liste des téléchargements", j.Name())
	}

	j := jobs.Job{Hash: hash, Title: film.Title, Year: film.Year, IMDbID: film.IMDbID, OutDir: outDir}
	j.Videos, j.Wanted = []string{}, []int{}
	for _, v := range cd.Videos {
		f, ok := torrentFile(info, v.Name)
		if !ok {
			return APIJob{}, fmt.Errorf("%s absent du torrent archive.org", v.Name)
		}
		j.Videos = append(j.Videos, f.Path)
		j.Wanted = append(j.Wanted, f.Index)
		j.Size += f.Size
	}

	// Room on the destination disk (raw files and mkv both go there).
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return APIJob{}, err
	}
	free := paths.FreeBytes(outDir)
	left, mkv := c.committedOn(outDir)
	if need := left + j.Size + max(mkv, j.Size); free >= 0 && free-need < c.minFree {
		return APIJob{}, fmt.Errorf("pas assez de place sur le disque de destination (%d Go libres)", free>>30)
	}

	c.endGlobalPause()
	j.DownloadDir = downloadsDir(outDir)
	if err := os.MkdirAll(j.DownloadDir, 0o755); err != nil {
		return APIJob{}, err
	}
	if j.Source, err = saveTorrent(hash, data); err != nil {
		return APIJob{}, err
	}
	if c.eng != nil {
		if err := c.addArchive(&j, data); err != nil {
			dropSource(j)
			return APIJob{}, err
		}
	}
	if err := jobs.Add(j); err != nil {
		if j.InEngine {
			_ = c.eng.Remove(j.Hash, true)
		}
		dropSource(j)
		return APIJob{}, err
	}
	if j.InEngine {
		dropSource(j) // the engine has it now
	}
	c.logf("%s: téléchargement lancé depuis Internet Archive (%s)", j.Name(), id)
	c.wake()
	return APIJob{Hash: j.Hash, Name: j.Name(), State: "pending"}, nil
}

// addArchive gives j's torrent to the engine with only j.Wanted wanted,
// upload capped.
func (c *Core) addArchive(j *jobs.Job, data []byte) error {
	h, err := c.eng.AddMetainfo(data, j.DownloadDir)
	if err != nil {
		return err
	}
	if h != "" && !strings.EqualFold(h, j.Hash) {
		_ = c.eng.Remove(h, true)
		return fmt.Errorf("le moteur a donné l'empreinte %s au lieu de %s", h, j.Hash)
	}
	if err := c.eng.SetWanted(j.Hash, j.Wanted); err != nil {
		_ = c.eng.Remove(j.Hash, true)
		return err
	}
	j.InEngine = true
	c.afterAdd(j.Hash)
	return nil
}

// torrentFile is the file of the torrent at name, a path relative to the
// item (archive.org torrents have the item identifier as root folder).
func torrentFile(info torrentfile.Info, name string) (torrentfile.File, bool) {
	for _, f := range info.Files {
		if f.Path == name {
			return f, true
		}
	}
	return torrentfile.File{}, false
}

// fetchArchiveTorrent downloads the .torrent of item id.
func fetchArchiveTorrent(ctx context.Context, hc *http.Client, id string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archive.TorrentURL(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "todown/"+version.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("téléchargement du torrent archive.org : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("torrent archive.org : %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("torrent archive.org vide")
	}
	return data, nil
}
