package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/uninstall"
)

func uninstallCmd() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	return runUninstall(os.Stdin, os.Stdout, os.Stderr, exe, stopRunningHost, uninstall.Run)
}

// stopRunningHost removes the unfinished downloads and stops the host, if
// one runs (it never starts one just to stop it).
func stopRunningHost() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cl, err := client.Dial(ctx)
	if err != nil {
		return nil
	}
	return uninstall.StopDownloads(ctx, cl)
}

// runUninstall lists what goes, asks to type "oui", stops the downloads,
// then removes everything. stop and run are injected for the tests.
func runUninstall(in io.Reader, out, errw io.Writer, exe string, stop func() error, run func(string) []error) int {
	fmt.Fprintln(out, "todown va être désinstallé :")
	for _, it := range uninstall.Plan(exe) {
		fmt.Fprintf(out, "  - %s : %s\n", it.Label, it.Path)
	}
	fmt.Fprintln(out, "Tes films (.mkv) et leur dossier sont gardés.")
	fmt.Fprint(out, "Tape « oui » pour continuer : ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.ToLower(strings.TrimSpace(line)) != "oui" {
		fmt.Fprintln(out, "Désinstallation annulée.")
		return 1
	}
	if err := stop(); err != nil {
		fmt.Fprintf(errw, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	errs := run(exe)
	for _, err := range errs {
		fmt.Fprintf(errw, "%s %v\n", errStyle.Render("✗"), err)
	}
	if len(errs) > 0 {
		return 1
	}
	fmt.Fprintf(out, "%s todown est désinstallé\n", okStyle.Render("✓"))
	return 0
}
