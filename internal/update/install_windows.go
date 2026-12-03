package update

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"github.com/abroudoux/todown/internal/proc"
)

const detachedProcess = 0x00000008 // DETACHED_PROCESS

// Install replaces exe with the downloaded todown.exe; the running exe is
// kept as todown.exe.old until CleanOld. It returns the function that starts
// the new version once this process has exited: the caller must quit right
// after calling it.
func Install(downloaded, exe string) (func() error, error) {
	return installFile(downloaded, exe)
}

// relaunchCmd is a hidden, detached PowerShell that waits for pid to exit,
// then starts exe.
func relaunchCmd(pid int, exe string) *exec.Cmd {
	quoted := "'" + strings.ReplaceAll(exe, "'", "''") + "'"
	script := fmt.Sprintf("Wait-Process -Id %d -ErrorAction SilentlyContinue; Start-Process -FilePath %s", pid, quoted)
	cmd := proc.Hide(exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script))
	cmd.SysProcAttr.CreationFlags |= detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP
	return cmd
}
