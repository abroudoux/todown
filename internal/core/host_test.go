package core

import (
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/jobs"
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
