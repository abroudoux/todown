package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/server"
)

// The host process (todown __serve) hosts the engine and core.Core; the
// other commands are its clients (package client), and start it when
// needed. `todown __watch`, run by launchd agents installed by older
// versions, is the same thing.

func init() {
	client.StartHost = startHost
}

// startHost starts the host: through launchd when its agent runs this
// todown (macOS), so the host gets the agent's environment, else detached.
func startHost() error {
	if kickAgent() {
		return nil
	}
	return client.Spawn()
}

// serveCmd is the host process. It stops by itself once nothing is in
// progress and no client called it for 5 minutes.
func serveCmd() int {
	release, ok, err := jobs.TryLockWatcher()
	if err != nil {
		logLine("erreur: %v", err)
		return 1
	}
	if !ok {
		return 0 // another host is already running
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c, done, err := openHost()
	if err != nil {
		logLine("erreur: %v", err)
		return 1
	}
	defer done()
	c.Logf = logLine
	logLine("hôte démarré (pid %d)", os.Getpid())
	s := &server.Server{Core: c, Agent: agentInstalled, Logf: logLine}
	if err := s.Serve(ctx); err != nil {
		logLine("erreur: %v", err)
		return 1
	}
	return 0
}

func logLine(format string, args ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// connect reaches the host (starting it if needed), for the commands that
// print text.
func connect(ctx context.Context) (*client.Client, bool) {
	cl, err := client.Connect(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return nil, false
	}
	return cl, true
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
	return 1
}

// watchCmd (todown watch) makes sure the host runs.
func watchCmd() int {
	if _, ok := connect(context.Background()); !ok {
		return 1
	}
	fmt.Println(okStyle.Render("●") + " suivi en arrière-plan actif (todown status pour voir l'avancement)")
	return 0
}

// jobStates are the labels of the queue states shown by todown status.
var jobStates = map[string]jobs.State{
	"pending": jobs.Pending, "quota": jobs.Pending, "processing": jobs.Running,
	"done": jobs.Done, "failed": jobs.Failed,
}

// statusCmd prints the queue with live progress, as the host sees it.
func statusCmd() int {
	ctx := context.Background()
	cl, ok := connect(ctx)
	if !ok {
		return 1
	}
	s, err := cl.Status(ctx)
	if err != nil {
		return fail(err)
	}
	// The films of todown, in the order they were added.
	var films = s.Downloads[:0:0]
	for _, d := range s.Downloads {
		if d.Job != nil {
			films = append(films, d)
		}
	}
	sort.SliceStable(films, func(a, b int) bool { return films[a].Added < films[b].Added })
	if len(films) == 0 {
		fmt.Println("Aucun film suivi.")
		return 0
	}

	for _, d := range films {
		line := fmt.Sprintf("%-14s %s", string(jobStates[d.Job.State]), d.Name)
		switch d.Job.State {
		case "pending", "quota":
			switch {
			case d.Job.State == "quota", d.State == "removed" && d.Job.Error != "":
				line += "  " + warnStyle.Render(d.Job.Error)
			case d.State == "removed":
				line += "  " + warnStyle.Render("torrent absent du moteur")
			default:
				line += dimStyle.Render(fmt.Sprintf("  %.1f%% · %s", d.Progress*100, describe(d)))
			}
		case "done":
			line = okStyle.Render(line) + "  " + dimStyle.Render(d.Job.Output)
		case "failed":
			line = errStyle.Render(line) + "  " + d.Job.Error
		}
		fmt.Println(line)
	}

	fmt.Println()
	if s.Watcher {
		fmt.Println(okStyle.Render("●") + " suivi en arrière-plan actif")
	} else {
		fmt.Println(dimStyle.Render("○ suivi en arrière-plan arrêté (relance avec: todown watch)"))
	}
	if agentSupported() {
		if s.Agent {
			fmt.Println(okStyle.Render("●") + " relance automatique launchd installée")
		} else {
			fmt.Println(dimStyle.Render("○ relance automatique non installée (todown install)"))
		}
	}
	fmt.Println(dimStyle.Render("journal: " + jobs.LogPath()))
	return 0
}

// retryCmd puts failed films back in the queue.
func retryCmd() int {
	ctx := context.Background()
	cl, ok := connect(ctx)
	if !ok {
		return 1
	}
	n, err := cl.Retry(ctx)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%d film(s) relancé(s), suivi en arrière-plan actif\n", n)
	return 0
}

// cleanCmd removes finished and failed films from the list (their mkv stays).
func cleanCmd() int {
	ctx := context.Background()
	cl, ok := connect(ctx)
	if !ok {
		return 1
	}
	n, err := cl.Clean(ctx)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%d film(s) retiré(s) de la liste\n", n)
	return 0
}
