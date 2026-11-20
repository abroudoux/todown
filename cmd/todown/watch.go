package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/transmission"
)

const pollEvery = 30 * time.Second

// startWatcher launches `todown __watch` as a detached background process that
// outlives the terminal. If a watcher is already running, the new one exits
// immediately (single-instance lock), so calling this every time is safe.
func startWatcher() error {
	// When the launchd agent is installed, let launchd start the watcher so it
	// runs with the agent's environment. kickstart without -k never kills a
	// running watcher.
	if agentInstalled() {
		if err := exec.Command("launchctl", "kickstart", launchdDomain()+"/"+agentLabel).Run(); err == nil {
			return nil
		}
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(jobs.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()

	cmd := exec.Command(exe, "__watch")
	cmd.Stdin = nil
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // detach from the terminal
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("lancement du suivi en arrière-plan: %w", err)
	}
	return cmd.Process.Release()
}

// watchCmd is the background loop: it polls Transmission and post-processes
// each queued film once its download is complete. It exits when the queue is empty.
func watchCmd() int {
	release, ok, err := jobs.TryLockWatcher()
	if err != nil {
		logLine("erreur: %v", err)
		return 1
	}
	if !ok {
		return 0 // another watcher is already running
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logLine("suivi démarré (pid %d)", os.Getpid())
	tr := newTransmission()
	unreachableSince := time.Time{}

	for {
		list, err := jobs.List()
		if err != nil {
			logLine("erreur de lecture de la file: %v", err)
			return 1
		}

		pending := 0
		for _, j := range list {
			if j.State != jobs.Pending && j.State != jobs.Running {
				continue
			}
			pending++

			st, err := tr.Get(j.Hash)
			if errors.Is(err, transmission.ErrUnreachable) {
				if unreachableSince.IsZero() {
					unreachableSince = time.Now()
					logLine("Transmission injoignable, nouvel essai toutes les %s", pollEvery)
				}
				break
			}
			if !unreachableSince.IsZero() {
				logLine("Transmission de nouveau joignable")
				unreachableSince = time.Time{}
			}
			if err != nil {
				logLine("%s: %v", j.Name(), err)
				jobs.Set(j.Hash, jobs.Failed, err.Error())
				notify("todown: échec", j.Name()+": "+err.Error())
				continue
			}
			if !st.Done() {
				continue
			}

			logLine("%s: téléchargement terminé, post-traitement", j.Name())
			jobs.Set(j.Hash, jobs.Running, "")
			err = finish(ctx, job{Title: j.Title, Year: j.Year, IMDbID: j.IMDbID, Source: st.Path(), OutDir: j.OutDir})
			if ctx.Err() != nil {
				jobs.Set(j.Hash, jobs.Pending, "") // resumed by the next watcher
				logLine("suivi interrompu")
				return 0
			}
			if err != nil {
				logLine("%s: échec: %v", j.Name(), err)
				jobs.Set(j.Hash, jobs.Failed, err.Error())
				notify("todown: échec", j.Name()+": "+firstLine(err))
				continue
			}
			jobs.Set(j.Hash, jobs.Done, finalPath(j))
			logLine("%s: prêt; %s", j.Name(), dropRaw(tr, j.Hash, j.Seed))
			notify("todown: film prêt 🎬", j.Name())
		}

		if pending == 0 {
			logLine("plus rien à suivre, arrêt")
			return 0
		}

		select {
		case <-ctx.Done():
			logLine("suivi arrêté")
			return 0
		case <-time.After(pollEvery):
		}
	}
}

func finalPath(j jobs.Job) string {
	return fmt.Sprintf("%s/%s/%s.mkv", j.OutDir, sanitize(j.Name()), sanitize(j.Name()))
}

func logLine(format string, args ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// notify shows a macOS notification (best effort).
func notify(title, msg string) {
	if os.Getenv("TODOWN_NO_NOTIFY") != "" {
		return
	}
	esc := func(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) }
	script := fmt.Sprintf(`display notification "%s" with title "%s"`, esc(msg), esc(title))
	_ = exec.Command("osascript", "-e", script).Run()
}

// statusCmd prints the queue with live progress from Transmission.
func statusCmd() int {
	list, err := jobs.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}

	running := false
	if release, ok, err := jobs.TryLockWatcher(); err == nil {
		if ok {
			release()
		} else {
			running = true
		}
	}

	if len(list) == 0 {
		fmt.Println("Aucun film suivi.")
		return 0
	}

	tr := newTransmission()
	for _, j := range list {
		line := fmt.Sprintf("%-14s %s", string(j.State), j.Name())
		switch j.State {
		case jobs.Pending:
			if st, err := tr.Get(j.Hash); err == nil {
				line += dimStyle.Render(fmt.Sprintf("  %.1f%% · %s", st.PercentDone*100, describe(st)))
			} else {
				line += "  " + warnStyle.Render(firstLine(err))
			}
		case jobs.Done:
			line = okStyle.Render(line) + "  " + dimStyle.Render(j.Output)
		case jobs.Failed:
			line = errStyle.Render(line) + "  " + j.Error
		}
		fmt.Println(line)
	}

	fmt.Println()
	if running {
		fmt.Println(okStyle.Render("●") + " suivi en arrière-plan actif")
	} else {
		fmt.Println(dimStyle.Render("○ suivi en arrière-plan arrêté (relance avec: todown watch)"))
	}
	if agentInstalled() {
		fmt.Println(okStyle.Render("●") + " relance automatique launchd installée")
	} else {
		fmt.Println(dimStyle.Render("○ relance automatique non installée (todown install)"))
	}
	fmt.Println(dimStyle.Render("journal: " + jobs.LogPath()))
	return 0
}

// cleanCmd removes finished and failed jobs from the queue.
func cleanCmd() int {
	removed := 0
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		out := l[:0]
		for _, j := range l {
			if j.State == jobs.Done || j.State == jobs.Failed {
				removed++
				continue
			}
			out = append(out, j)
		}
		return out, nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	fmt.Printf("%d film(s) retiré(s) de la liste\n", removed)
	return 0
}

// retryCmd puts failed jobs back in the queue and restarts the watcher.
func retryCmd() int {
	n := 0
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		for i := range l {
			if l[i].State == jobs.Failed {
				l[i].State, l[i].Error = jobs.Pending, ""
				n++
			}
		}
		return l, nil
	})
	if err == nil {
		err = startWatcher()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	fmt.Printf("%d film(s) relancé(s), suivi en arrière-plan actif\n", n)
	return 0
}
