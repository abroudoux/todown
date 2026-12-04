package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

func job(t *testing.T, hash string) jobs.Job {
	t.Helper()
	l, err := jobs.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range l {
		if j.Hash == hash {
			return j
		}
	}
	t.Fatalf("job %s absent", hash)
	return jobs.Job{}
}

func hasJob(t *testing.T, hash string) bool {
	t.Helper()
	l, _ := jobs.List()
	for _, j := range l {
		if j.Hash == hash {
			return true
		}
	}
	return false
}

func TestRunAddsQueuedJobsToEngine(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	dl := t.TempDir()

	torrentFile := filepath.Join(t.TempDir(), "x.torrent")
	data := testMetainfo(t, "Faces.mkv")
	os.WriteFile(torrentFile, data, 0o644)
	h2, _ := infoHash(data)

	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968, Source: "magnet:?xt=urn:btih:aaaa&dn=Faces", DownloadDir: dl})
	jobs.Add(jobs.Job{Hash: h2, Title: "Husbands", Year: 1970, Source: torrentFile, DownloadDir: dl})
	jobs.Add(jobs.Job{Hash: "old", Title: "Sans source"}) // older job: nothing to add it from

	if _, err := c.step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fe.added) != 2 || fe.added[0] != (addCall{"magnet", "magnet:?xt=urn:btih:aaaa&dn=Faces", dl}) ||
		fe.added[1].kind != "metainfo" || fe.added[1].dir != dl {
		t.Fatalf("ajouts = %+v", fe.added)
	}
	if fe.limits["aaaa"] != 20 || fe.limits[h2] != 20 {
		t.Fatalf("envoi non limité à 20 Ko/s: %v", fe.limits)
	}
	if j := job(t, "aaaa"); j.State != jobs.Pending {
		t.Fatalf("job = %+v", j)
	}
	if j := job(t, "old"); j.State != jobs.Pending || !strings.Contains(j.Error, "todown config engine transmission") {
		t.Fatalf("un job lancé avec Transmission doit attendre avec une indication: %+v", j)
	}
	if !job(t, "aaaa").InEngine {
		t.Fatal("job ajouté par l'hôte non marqué InEngine")
	}
	if _, err := os.Stat(torrentFile); err == nil && filepath.Dir(torrentFile) == torrentsDir() {
		t.Fatal(".torrent gardé après l'ajout")
	}

	// A second pass does not add it again.
	c.step(context.Background())
	if len(fe.added) != 2 {
		t.Fatalf("ajouté deux fois: %+v", fe.added)
	}
}

func TestRunFinishesDownloadedFilm(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, aw, notes := newTest(t, fe)
	raw := filepath.Join(t.TempDir(), "Faces (1968) [1080p]")
	fe.put(engine.Torrent{Hash: "aaaa", Name: "Faces", Path: raw, State: engine.Done, Progress: 1})
	saved := filepath.Join(torrentsDir(), "aaaa.torrent")
	os.MkdirAll(filepath.Dir(saved), 0o755)
	os.WriteFile(saved, []byte("d4:infoe"), 0o644)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968, OutDir: "/films", Source: saved})

	var got Film
	c.finish = func(ctx context.Context, f Film) (string, error) {
		got = f
		return "/films/(1968) Faces - 2h10.mkv", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.ExitWhenIdle = true
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got.Source != raw || got.OutDir != "/films" || got.Title != "Faces" {
		t.Fatalf("finish appelé avec %+v", got)
	}
	j := job(t, "aaaa")
	if j.State != jobs.Done || j.Output != "/films/(1968) Faces - 2h10.mkv" {
		t.Fatalf("job = %+v", j)
	}
	if len(fe.removed) != 1 || fe.removed[0] != (removeCall{"aaaa", true}) {
		t.Fatalf("fichiers bruts non supprimés: %+v", fe.removed)
	}
	if _, err := os.Stat(saved); !os.IsNotExist(err) {
		t.Fatal(".torrent gardé après le film")
	}
	if len(*notes) != 1 || !strings.Contains((*notes)[0].title, "prêt") {
		t.Fatalf("notifications = %+v", *notes)
	}
	if on, ok := aw.last(); !ok || on {
		t.Fatalf("la veille doit être de nouveau permise en sortie: %v", aw.log)
	}
}

func TestRunWaitsForSubtitleQuota(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, aw, notes := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "aaaa", Name: "Faces", Path: "/raw/Faces", State: engine.Done, Progress: 1})
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968, OutDir: "/films"})

	reset := time.Now().Add(time.Hour).Round(time.Second)
	calls := 0
	c.finish = func(ctx context.Context, f Film) (string, error) {
		calls++
		return "", &opensubtitles.QuotaError{ResetAt: reset}
	}
	for range 2 {
		if _, err := c.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("finish appelé %d fois, attendu 1 (attente du quota)", calls)
	}
	j := job(t, "aaaa")
	if j.State != jobs.Pending || !j.RetryAt.Equal(reset.Add(time.Minute)) || !strings.Contains(j.Error, "quota") {
		t.Fatalf("job = %+v", j)
	}
	if len(*notes) != 1 || !strings.Contains((*notes)[0].title, "sous-titres") {
		t.Fatalf("une seule notification attendue: %+v", *notes)
	}
	if len(fe.removed) != 0 {
		t.Fatal("fichiers bruts supprimés avant le .mkv")
	}
	if on, _ := aw.last(); on {
		t.Fatal("un film qui attend le quota ne doit pas empêcher la veille")
	}
	s, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Downloads) != 1 || s.Downloads[0].Job == nil || s.Downloads[0].Job.State != "quota" {
		t.Fatalf("status = %+v", s.Downloads)
	}

	// Once the quota resets, the film is made.
	jobs.Wait("aaaa", time.Now().Add(-time.Second), "quota")
	c.finish = func(ctx context.Context, f Film) (string, error) { calls++; return "/films/x.mkv", nil }
	c.step(context.Background())
	if calls != 2 || job(t, "aaaa").State != jobs.Done {
		t.Fatalf("film non repris après le quota: %+v", job(t, "aaaa"))
	}
}

func TestKeepAwakeWhileDownloading(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, aw, _ := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "aaaa", Name: "Faces", State: engine.Downloading, Progress: 0.3})
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces"})

	c.step(context.Background())
	if on, _ := aw.last(); !on {
		t.Fatal("veille non empêchée pendant un téléchargement")
	}
	jobs.SetPaused(true)
	c.step(context.Background())
	if on, _ := aw.last(); on {
		t.Fatal("veille empêchée alors que tout est en pause")
	}
	jobs.SetPaused(false)
	c.step(context.Background())
	if on, _ := aw.last(); !on {
		t.Fatal("veille non empêchée à la reprise")
	}
}

func TestRunFailureIsReported(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, notes := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "aaaa", Name: "Faces", Path: "/raw", State: engine.Done, Progress: 1})
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968})
	c.finish = func(ctx context.Context, f Film) (string, error) { return "", errors.New("ffmpeg: boom\ndétails") }
	c.step(context.Background())
	if j := job(t, "aaaa"); j.State != jobs.Failed || !strings.Contains(j.Error, "boom") {
		t.Fatalf("job = %+v", j)
	}
	if len(*notes) != 1 || (*notes)[0].msg != "Faces (1968): ffmpeg: boom" {
		t.Fatalf("notifications = %+v", *notes)
	}
	if len(fe.removed) != 0 {
		t.Fatal("fichiers bruts supprimés après un échec")
	}
}

func TestRunWaitsWhileEngineUnreachable(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	fe.unreachable = true
	c, _, _ := newTest(t, fe)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: "magnet:?xt=urn:btih:aaaa"})
	n, err := c.step(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("step = %d, %v", n, err)
	}
	if j := job(t, "aaaa"); j.State != jobs.Pending {
		t.Fatalf("un moteur injoignable ne doit pas faire échouer le film: %+v", j)
	}
}

func TestRunWithoutEngineFails(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	if err := c.Run(context.Background()); err == nil {
		t.Fatal("Run sans moteur doit échouer")
	}
}

// A removal asked by another process between the host's read of the queue
// and its action must win: the film is not converted.
func TestDeleteFromOtherProcessDuringStepWins(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	host, _, _ := newTest(t, fe)
	client, _, _ := newTest(t, nil)
	fe.put(engine.Torrent{Hash: "aaaa", Name: "Faces", Path: "/raw/Faces", State: engine.Done, Progress: 1})
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968, InEngine: true})
	host.afterList = func() {
		if r := client.Delete("aaaa"); r.Deleted != 1 {
			t.Errorf("Delete = %+v", r)
		}
	}
	called := false
	host.finish = func(ctx context.Context, f Film) (string, error) { called = true; return "/x.mkv", nil }
	host.step(context.Background())
	if called {
		t.Fatal("film converti alors qu'il venait d'être retiré")
	}
	if j := job(t, "aaaa"); j.State != jobs.Removing {
		t.Fatalf("retrait écrasé: %+v", j)
	}
	host.afterList = nil
	host.step(context.Background())
	if hasJob(t, "aaaa") || len(fe.removed) != 1 || fe.removed[0] != (removeCall{"aaaa", true}) {
		t.Fatalf("retrait non terminé: %+v", fe.removed)
	}
}

// A removal by the host itself between its read of the queue and the
// reconcile must not bring the torrent back.
func TestDeleteDuringStepIsNotReAdded(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	host, _, _ := newTest(t, fe)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: "magnet:?xt=urn:btih:aaaa", DownloadDir: t.TempDir()})
	host.afterList = func() { host.Delete("aaaa") }
	host.step(context.Background())
	if len(fe.added) != 0 || hasJob(t, "aaaa") {
		t.Fatalf("torrent retiré puis rajouté: %+v", fe.added)
	}
}

func TestVanishedTorrentIsNotResurrected(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	host, _, notes := newTest(t, fe)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: "magnet:?xt=urn:btih:aaaa", InEngine: true})
	host.step(context.Background())
	if len(fe.added) != 0 {
		t.Fatalf("torrent disparu rajouté: %+v", fe.added)
	}
	if j := job(t, "aaaa"); j.State != jobs.Failed || !strings.Contains(j.Error, "introuvable") {
		t.Fatalf("job = %+v", j)
	}
	if len(*notes) != 1 {
		t.Fatalf("notifications = %+v", *notes)
	}
}

func TestTransmissionJobsWaitUnderEmbeddedEngine(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	host, _, _ := newTest(t, fe) // engine not configured: embedded
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces"})
	n, err := host.step(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("step = %d, %v (un tel job ne doit pas garder le suivi en vie)", n, err)
	}
	j := job(t, "aaaa")
	if j.State != jobs.Pending || j.Error != "téléchargement lancé avec Transmission : todown config engine transmission" {
		t.Fatalf("job = %+v", j)
	}

	host.cfg.Engine = "transmission"
	host.step(context.Background())
	if j := job(t, "aaaa"); j.State != jobs.Failed {
		t.Fatalf("avec Transmission configuré, un torrent absent est un échec: %+v", j)
	}
}

func TestReAddWhilePausedStaysPaused(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	host, _, _ := newTest(t, fe)
	jobs.SetPaused(true)
	host.lastPaused.Store(true)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: "magnet:?xt=urn:btih:aaaa", DownloadDir: t.TempDir()})
	host.step(context.Background())
	if len(fe.added) != 1 || len(fe.stopped) != 1 || fe.stopped[0] != "aaaa" {
		t.Fatalf("ajouté %+v, arrêtés %v", fe.added, fe.stopped)
	}
}

func TestRunPassesVideosToFinish(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	raw := filepath.Join(t.TempDir(), "Fanny och Alexander")
	fe.put(engine.Torrent{Hash: "bbbb", Name: "Fanny", Path: raw, State: engine.Done, Progress: 1})
	jobs.Add(jobs.Job{Hash: "bbbb", Title: "Fanny och Alexander", Year: 1982, OutDir: "/films", Videos: []string{"E01.mp4", "E02.mp4"}})

	var got Film
	c.finish = func(ctx context.Context, f Film) (string, error) {
		got = f
		return "/films/(1982) Fanny och Alexander", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.ExitWhenIdle = true
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got.Source != raw || strings.Join(got.Videos, "|") != "E01.mp4|E02.mp4" {
		t.Fatalf("finish appelé avec %+v", got)
	}
	if j := job(t, "bbbb"); j.State != jobs.Done || j.Output != "/films/(1982) Fanny och Alexander" {
		t.Fatalf("job = %+v", j)
	}
}

func TestReAddAppliesWanted(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	jobs.Add(jobs.Job{Hash: "cccc", Title: "Film", Year: 1970, Source: "magnet:?xt=urn:btih:cccc", DownloadDir: t.TempDir(), Wanted: []int{2}})

	if _, err := c.step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fe.wanted["cccc"]; !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("fichiers voulus = %v, attendu [2]", got)
	}
	if j := job(t, "cccc"); !j.InEngine || j.State != jobs.Pending {
		t.Fatalf("job = %+v", j)
	}
}

// A film that fails during the host's re-add must not leave its saved
// .torrent in the state folder.
func TestReAddFailureDropsSavedTorrent(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	fe.wantedErr = errors.New("fichiers inconnus")
	host, _, _ := newTest(t, fe)
	saved, err := saveTorrent("aaaa", []byte("d4:infoe"))
	if err != nil {
		t.Fatal(err)
	}
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: saved, DownloadDir: t.TempDir(), Wanted: []int{0}})
	host.step(context.Background())
	if j := job(t, "aaaa"); j.State != jobs.Failed {
		t.Fatalf("job = %+v", j)
	}
	if _, err := os.Stat(saved); !os.IsNotExist(err) {
		t.Fatalf(".torrent gardé après l'échec: %v", err)
	}
}
