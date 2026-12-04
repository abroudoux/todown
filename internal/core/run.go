package core

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

// Run is the host loop: it gives the queued films to the engine, turns each
// finished download into an mkv, applies the global pause and the removals
// asked by other processes, and keeps the computer awake while films
// download or convert. It runs until ctx is done (or, with ExitWhenIdle,
// until nothing is left to follow).
//
// The caller holds the single-instance lock (jobs.TryLockWatcher), taken
// before opening the engine: one host at a time.
func (c *Core) Run(ctx context.Context) error {
	if c.eng == nil {
		return ErrNoEngine
	}
	defer c.awake.set(false)
	c.lastPaused.Store(jobs.Paused())
	for {
		pending, err := c.step(ctx)
		if ctx.Err() != nil {
			c.logf("suivi arrêté")
			return nil
		}
		if err != nil {
			return err
		}
		if pending == 0 && c.ExitWhenIdle {
			c.logf("plus rien à suivre, arrêt")
			return nil
		}
		select {
		case <-ctx.Done():
			c.logf("suivi arrêté")
			return nil
		case <-c.kick:
		case <-time.After(c.PollEvery):
		}
	}
}

// step looks at every followed film once. It returns how many are still
// pending.
func (c *Core) step(ctx context.Context) (int, error) {
	list, err := jobs.List()
	if err != nil {
		c.logf("erreur de lecture de la file: %v", err)
		return 0, err
	}
	if c.afterList != nil {
		c.afterList()
	}
	paused := jobs.Paused()
	if paused != c.lastPaused.Load() {
		if err := c.applyPause(paused); err == nil {
			c.lastPaused.Store(paused)
		}
	}

	pending, active := 0, false
	for _, j := range list {
		if j.State == jobs.Removing {
			c.removeLater(j)
			continue
		}
		if j.State != jobs.Pending && j.State != jobs.Running {
			continue
		}
		if time.Now().Before(j.RetryAt) {
			pending++
			continue // waiting for the subtitle quota to reset: no need to stay awake
		}

		t, err := c.eng.Get(j.Hash)
		if unreachable(err) {
			pending++
			active = true
			if c.unreachableSince.IsZero() {
				c.unreachableSince = time.Now()
				c.logf("moteur torrent injoignable, nouvel essai toutes les %s", c.PollEvery)
			}
			break
		}
		if !c.unreachableSince.IsZero() {
			c.logf("moteur torrent de nouveau joignable")
			c.unreachableSince = time.Time{}
		}
		if err != nil {
			if c.reconcile(j.Hash, err) {
				pending++
				active = true
			}
			continue
		}
		pending++
		active = true
		if t.State != engine.Done {
			continue
		}
		if !c.process(ctx, j, t) {
			return pending, nil // interrupted
		}
	}
	c.awake.set(active && !paused)
	return pending, nil
}

// transmissionHint is shown on films started with Transmission by older
// versions while the embedded engine is configured.
const transmissionHint = "téléchargement lancé avec Transmission : todown config engine transmission"

func following(j jobs.Job) bool { return j.State == jobs.Pending || j.State == jobs.Running }

// reconcile handles a followed film whose torrent the engine does not know
// (getErr). A film queued by a process without the engine is added now; a
// torrent that vanished after being added is a failure. It works on the
// job as it is now, not on the list read by step: a removal asked in the
// meantime wins. It returns whether the film is still being downloaded.
func (c *Core) reconcile(hash string, getErr error) bool {
	j := jobOf(hash)
	if j.Hash == "" || !following(j) {
		return false // removed or changed meanwhile
	}
	switch {
	case j.InEngine:
		c.fail(j, errors.New("torrent introuvable dans le moteur (retiré ?)"))
		return false
	case j.Source == "" && c.engineName() == config.EngineEmbedded:
		// Started with Transmission by an older version: its torrent is
		// still there, waiting for the user to switch engines.
		if j.Error != transmissionHint {
			jobs.Claim(hash, following, func(x *jobs.Job) { x.Error = transmissionHint })
		}
		return false
	case j.Source == "":
		c.fail(j, getErr)
		return false
	}
	if _, err := c.addSource(j); err != nil {
		if unreachable(err) {
			return true
		}
		dropSource(j)
		c.fail(j, err)
		return false
	}
	if len(j.Wanted) > 0 {
		if err := c.eng.SetWanted(hash, j.Wanted); err != nil {
			_ = c.eng.Remove(hash, true) // do not download the unwanted files
			dropSource(j)
			c.fail(j, err)
			return false
		}
	}
	if _, ok, _ := jobs.Claim(hash, following, func(x *jobs.Job) { x.InEngine = true }); !ok {
		_ = c.eng.Remove(hash, true) // removed while being added
		return false
	}
	dropSource(j)
	c.afterAdd(hash)
	c.logf("%s: téléchargement lancé", j.Name())
	return true
}

// fail marks a followed film as failed and tells the user.
func (c *Core) fail(j jobs.Job, err error) {
	if _, ok, _ := jobs.Claim(j.Hash, following, func(x *jobs.Job) {
		x.State, x.Error, x.RetryAt = jobs.Failed, err.Error(), time.Time{}
	}); !ok {
		return
	}
	c.logf("%s: %v", j.Name(), err)
	c.Notify("todown: échec", j.Name()+": "+firstLine(err))
}

// process turns the downloaded film j into an mkv. It returns false when
// interrupted (the film then stays queued for the next host). A film
// removed or changed since the queue was read is left alone.
func (c *Core) process(ctx context.Context, j jobs.Job, t engine.Torrent) bool {
	j, ok, err := jobs.Claim(j.Hash, following, func(x *jobs.Job) {
		x.State, x.Error = jobs.Running, "" // RetryAt kept: one notification per quota wait
	})
	if err != nil || !ok {
		return true
	}
	c.logf("%s: téléchargement terminé, post-traitement", j.Name())
	out, err := c.finish(ctx, Film{Title: j.Title, Year: j.Year, IMDbID: j.IMDbID, Source: t.Path, OutDir: j.OutDir, Videos: j.Videos})
	if ctx.Err() != nil {
		jobs.Set(j.Hash, jobs.Pending, "") // resumed by the next host
		c.logf("suivi interrompu")
		return false
	}
	var quota *opensubtitles.QuotaError
	if errors.As(err, &quota) {
		at := quota.ResetAt.Add(time.Minute)
		jobs.Wait(j.Hash, at, quota.Error())
		c.logf("%s: %v, reprise automatique à %s", j.Name(), quota, at.Local().Format("15:04"))
		if j.RetryAt.IsZero() {
			c.Notify("todown: sous-titres en attente", j.Name()+": "+quota.Error())
		}
		return true
	}
	if err != nil {
		c.logf("%s: échec: %v", j.Name(), err)
		jobs.Set(j.Hash, jobs.Failed, err.Error())
		c.Notify("todown: échec", j.Name()+": "+firstLine(err))
		return true
	}
	jobs.Set(j.Hash, jobs.Done, out)
	j.Output = out
	c.logf("%s: prêt; %s", j.Name(), c.dropRaw(j))
	c.Notify("todown: film prêt 🎬", j.Name())
	return true
}

// FinishNow makes the mkv of the film hash, whose download is complete,
// right away (todown -w). It returns the mkv path.
func (c *Core) FinishNow(ctx context.Context, hash string) (string, error) {
	if c.eng == nil {
		return "", ErrNoEngine
	}
	hash = strings.ToLower(hash)
	list, err := jobs.List()
	if err != nil {
		return "", err
	}
	for _, j := range list {
		if j.Hash != hash {
			continue
		}
		t, err := c.eng.Get(hash)
		if err != nil {
			return "", err
		}
		if t.State != engine.Done {
			return "", errors.New("téléchargement pas encore terminé")
		}
		if !c.process(ctx, j, t) {
			return "", errors.New("annulé")
		}
		j = jobOf(hash)
		if j.State == jobs.Done {
			return j.Output, nil
		}
		return "", errors.New(j.Error)
	}
	return "", errors.New("film inconnu de todown")
}

func jobOf(hash string) jobs.Job {
	list, _ := jobs.List()
	for _, j := range list {
		if j.Hash == hash {
			return j
		}
	}
	return jobs.Job{}
}

// dropRaw removes a finished torrent and its raw files from the engine once
// the mkv exists, unless the film is kept for seeding (Transmission, older
// jobs). It returns what was done.
func (c *Core) dropRaw(j jobs.Job) string {
	dropSource(j)
	if j.Seed {
		return "fichiers bruts conservés: le torrent continue à partager"
	}
	if err := c.removeTorrent(j.Hash, j.Output); err != nil {
		return "fichiers bruts non supprimés: " + err.Error()
	}
	return "torrent arrêté et fichiers bruts supprimés (seul le .mkv reste)"
}

// removeTorrent removes hash from the engine with its own files, except
// when they hold keep (the final mkv, which is never touched). A torrent
// the engine does not know is already gone.
func (c *Core) removeTorrent(hash, keep string) error {
	t, err := c.eng.Get(hash)
	if unreachable(err) {
		return err
	}
	if err != nil {
		return nil
	}
	data := !(keep != "" && t.Path != "" && within(keep, t.Path))
	return c.eng.Remove(hash, data)
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// removeLater completes a removal asked by a process without the engine.
func (c *Core) removeLater(j jobs.Job) {
	if err := c.removeTorrent(j.Hash, j.Output); err != nil {
		return // engine unreachable: next time
	}
	dropSource(j)
	_ = forget(j.Hash)
	c.logf("%s: retiré", j.Name())
}

// applyPause pauses or resumes every unfinished torrent of the engine.
func (c *Core) applyPause(pause bool) error {
	list, err := c.eng.List()
	if err != nil {
		return err
	}
	var hashes []string
	for _, t := range list {
		if t.State != engine.Done {
			hashes = append(hashes, t.Hash)
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	if pause {
		return c.eng.Stop(hashes...)
	}
	return c.eng.Start(hashes...)
}
