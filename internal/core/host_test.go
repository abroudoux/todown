package core

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/lists"
)

func TestRecoverInterruptedPutsRunningBackInQueue(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces"})
	jobs.Add(jobs.Job{Hash: "bbbb", Title: "Husbands"})
	jobs.Set("aaaa", jobs.Running, "")
	jobs.Set("bbbb", jobs.Done, "/films/Husbands.mkv")

	n, err := c.RecoverInterrupted()
	if err != nil || n != 1 {
		t.Fatalf("RecoverInterrupted = %d, %v", n, err)
	}
	if j := job(t, "aaaa"); j.State != jobs.Pending {
		t.Fatalf("un film resté en traitement après un arrêt brutal doit revenir en attente: %+v", j)
	}
	if j := job(t, "bbbb"); j.State != jobs.Done {
		t.Fatalf("film terminé modifié: %+v", j)
	}
}

func TestBusy(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	if c.Busy() {
		t.Fatal("file vide: rien en cours")
	}
	jobs.Add(jobs.Job{Hash: "done", Title: "Fini"})
	jobs.Set("done", jobs.Done, "/x.mkv")
	jobs.Add(jobs.Job{Hash: "quota", Title: "Quota"})
	jobs.Wait("quota", time.Now().Add(time.Hour), "quota")
	jobs.Add(jobs.Job{Hash: "old", Title: "Transmission"})
	jobs.Claim("old", following, func(j *jobs.Job) { j.Error = transmissionHint })
	if c.Busy() {
		t.Fatal("ni un film terminé, ni l'attente du quota, ni un film laissé à Transmission ne retiennent l'hôte")
	}

	jobs.Add(jobs.Job{Hash: "dl", Title: "En cours", Source: "magnet:?xt=urn:btih:dl"})
	if !c.Busy() {
		t.Fatal("un film en attente de téléchargement retient l'hôte")
	}
	jobs.Set("dl", jobs.Removing, "")
	if !c.Busy() {
		t.Fatal("un retrait à terminer retient l'hôte")
	}
	jobs.Set("dl", jobs.Running, "")
	if !c.Busy() {
		t.Fatal("une conversion en cours retient l'hôte")
	}
}

func TestRetryPutsFailedBack(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces"})
	jobs.Set("aaaa", jobs.Failed, "boom")
	n, err := c.Retry()
	if err != nil || n != 1 {
		t.Fatalf("Retry = %d, %v", n, err)
	}
	if j := job(t, "aaaa"); j.State != jobs.Pending || j.Error != "" {
		t.Fatalf("job = %+v", j)
	}
}

func TestRetryReleasesFilmsWaitingForSubtitles(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Prêt-à-porter"})
	jobs.Wait("aaaa", time.Now().Add(24*time.Hour), "OpenSubtitles refuse l'accès")
	jobs.Add(jobs.Job{Hash: "bbbb", Title: "Faces"}) // in progress: untouched
	n, err := c.Retry()
	if err != nil || n != 1 {
		t.Fatalf("Retry = %d, %v", n, err)
	}
	if j := job(t, "aaaa"); j.State != jobs.Pending || !j.RetryAt.IsZero() || j.Error != "" {
		t.Fatalf("job = %+v", j)
	}
}

func TestBusyIgnoresPausedFilms(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", InEngine: true})
	fe.put(engine.Torrent{Hash: "aaaa", State: engine.Paused})
	if c.Busy() {
		t.Fatal("un film mis en pause ne retient pas l'hôte")
	}
	fe.put(engine.Torrent{Hash: "aaaa", State: engine.Downloading})
	if !c.Busy() {
		t.Fatal("un film qui se télécharge retient l'hôte")
	}

	// Pause globale : ni les téléchargements ni les films pas encore ajoutés
	// ne retiennent l'hôte, mais un film téléchargé à convertir si.
	jobs.SetPaused(true)
	jobs.Add(jobs.Job{Hash: "bbbb", Title: "Husbands", Source: "magnet:?xt=urn:btih:bbbb"})
	if c.Busy() {
		t.Fatal("pause globale: rien en cours")
	}
	fe.put(engine.Torrent{Hash: "aaaa", State: engine.Done})
	if !c.Busy() {
		t.Fatal("un film téléchargé reste à convertir, même en pause globale")
	}
}

func TestImportListStopsWithContext(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	u := "https://letterboxd.com/u/list/cassavetes/"
	lists.Update(func(s *lists.Store) error {
		s.Missing = []lists.Missing{{Slug: "old", Name: "Ancien", URL: u}}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/u/list/cassavetes/" {
			cancel() // the host stops while the list is read
			return reply(200, `<meta property="og:title" content="Cassavetes">
<div data-target-link="/film/husbands/" data-item-name="Husbands (1970)"></div>`), nil
		}
		return reply(200, `<meta property="og:title" content="Husbands (1970)">`), nil
	})}
	_, err := c.ImportList(ctx, u, t.TempDir(), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ImportList = %v, context.Canceled attendu", err)
	}
	if len(fe.added) != 0 {
		t.Fatalf("rien ne doit être lancé: %+v", fe.added)
	}
	s, _ := lists.Load()
	if s.Importing != "" || len(s.Missing) != 1 || s.Missing[0].Slug != "old" {
		t.Fatalf("store = %+v", s)
	}
}
