//go:build darwin

package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/abroudoux/todown/internal/jobs"
)

const agentLabel = "com.todown.watcher"

// agentInterval: launchd starts the host (`todown __serve`) at login and
// then every agentInterval seconds. The single-instance lock makes extra
// starts exit immediately, and an idle host stops after 5 minutes.
const agentInterval = 1800

// Environment variables copied into the agent: launchd does not read ~/.zshrc.
var agentEnvVars = []string{
	"OPENSUBTITLES_API_KEY", "OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD",
	"TRANSMISSION_URL", "TRANSMISSION_USER", "TRANSMISSION_PASS",
	"TODOWN_STATE_DIR",
}

func plistPath(label string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func installCmd() int {
	if err := installAgent(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	return 0
}

// Agent of the former daily list sync, removed on install and uninstall.
const legacyListAgentLabel = "com.todown.lists"

func installAgent() error {
	path, missing, err := writeAgent(agentLabel, []string{"__serve"},
		"\t<key>StartInterval</key>\n\t<integer>"+fmt.Sprint(agentInterval)+"</integer>\n")
	if err != nil {
		return err
	}
	fmt.Printf("%s relance automatique installée (au démarrage de session + toutes les %d min)\n",
		okStyle.Render("✓"), agentInterval/60)
	fmt.Printf("  %s\n", dimStyle.Render(path))
	if len(missing) > 0 {
		fmt.Printf("  %s variables absentes de ce terminal, non copiées: %s\n", warnStyle.Render("!"), strings.Join(missing, ", "))
	}
	fmt.Printf("  %s\n", dimStyle.Render("si tu changes tes variables OPENSUBTITLES_*/TRANSMISSION_*, relance: todown install"))
	return removeAgent(legacyListAgentLabel)
}

// writeAgent writes and (re)loads a LaunchAgent running todown with args,
// at login and on schedule (a plist fragment). It returns the plist path and
// the OpenSubtitles variables missing from the environment.
func writeAgent(label string, args []string, schedule string) (string, []string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", nil, err
	}
	home, _ := os.UserHomeDir()

	env := map[string]string{
		"HOME": home,
		// launchd's default PATH lacks Homebrew (ffmpeg) and ~/.local/bin.
		"PATH": strings.Join([]string{
			filepath.Dir(exe), "/opt/homebrew/bin", "/usr/local/bin",
			filepath.Join(home, ".local", "bin"), "/usr/bin", "/bin", "/usr/sbin", "/sbin",
		}, ":"),
	}
	var missing []string
	for _, k := range agentEnvVars {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		} else if strings.HasPrefix(k, "OPENSUBTITLES_") {
			missing = append(missing, k)
		}
	}

	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
		return "", nil, err
	}
	plist := renderPlist(label, append([]string{exe}, args...), schedule, env)

	path := plistPath(label)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", nil, err
	}
	// 0600: the plist holds the OpenSubtitles password.
	if err := os.WriteFile(path, plist, 0o600); err != nil {
		return "", nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", nil, err
	}

	// Reload: bootout fails harmlessly when the agent is not loaded yet.
	_ = exec.Command("launchctl", "bootout", launchdDomain()+"/"+label).Run()
	if out, err := exec.Command("launchctl", "bootstrap", launchdDomain(), path).CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("launchctl bootstrap: %v %s", err, strings.TrimSpace(string(out)))
	}
	return path, missing, nil
}

func removeAgent(label string) error {
	_ = exec.Command("launchctl", "bootout", launchdDomain()+"/"+label).Run()
	err := os.Remove(plistPath(label))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func uninstallCmd() int {
	err := errors.Join(removeAgent(agentLabel), removeAgent(legacyListAgentLabel))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	fmt.Printf("%s relance automatique désinstallée\n", okStyle.Render("✓"))
	return 0
}

// agentSupported: the relaunch agent exists on macOS only.
func agentSupported() bool { return true }

// kickAgent asks launchd to start the host when the agent is installed and
// starts this very todown on the same state folder, so the host runs with
// the agent's environment. kickstart without -k never kills a running host.
func kickAgent() bool {
	if !agentRunsThis() || !agentInstalled() {
		return false
	}
	return exec.Command("launchctl", "kickstart", launchdDomain()+"/"+agentLabel).Run() == nil
}

// agentRunsThis reports whether the agent's plist runs this executable with
// this process's state folder: otherwise the host it starts would not be
// the one this process looks for (another build, TODOWN_STATE_DIR).
func agentRunsThis() bool {
	data, err := os.ReadFile(plistPath(agentLabel))
	if err != nil {
		return false
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return false
	}
	plist := string(data)
	str := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return "<string>" + b.String() + "</string>"
	}
	if !strings.Contains(plist, str(exe)) {
		return false
	}
	state := os.Getenv("TODOWN_STATE_DIR")
	hasState := strings.Contains(plist, "<key>TODOWN_STATE_DIR</key>")
	return state == "" && !hasState || state != "" && hasState && strings.Contains(plist, str(state))
}

// agentInstalled reports whether the launchd agent is loaded.
func agentInstalled() bool { return agentLoaded(agentLabel) }

func agentLoaded(label string) bool {
	return exec.Command("launchctl", "print", launchdDomain()+"/"+label).Run() == nil
}

func renderPlist(label string, argv []string, schedule string, env map[string]string) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + esc(label) + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range argv {
		b.WriteString("\t\t<string>" + esc(a) + "</string>\n")
	}
	b.WriteString(`	</array>
	<key>RunAtLoad</key>
	<true/>
` + schedule + `	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>` + esc(jobs.LogPath()) + `</string>
	<key>StandardErrorPath</key>
	<string>` + esc(jobs.LogPath()) + `</string>
	<key>EnvironmentVariables</key>
	<dict>
`)
	for _, k := range sortedKeys(env) {
		b.WriteString("\t\t<key>" + esc(k) + "</key>\n\t\t<string>" + esc(env[k]) + "</string>\n")
	}
	b.WriteString("\t</dict>\n</dict>\n</plist>\n")
	return []byte(b.String())
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
