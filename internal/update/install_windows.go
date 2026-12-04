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

// relaunchCmd is a hidden, detached PowerShell that waits for pid to exit
// (20 s at most, then stops it), starts exe, then removes exe.old once
// nothing runs it any more (the old host is stopped by the new app).
func relaunchCmd(pid int, exe string) *exec.Cmd {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := fmt.Sprintf("Wait-Process -Id %[1]d -Timeout 20 -ErrorAction SilentlyContinue; "+
		"Stop-Process -Id %[1]d -Force -ErrorAction SilentlyContinue; "+
		"Start-Process -FilePath %[2]s; "+
		"for ($i = 0; $i -lt 60 -and (Test-Path -LiteralPath %[3]s); $i++) { "+
		"Start-Sleep -Seconds 2; Remove-Item -LiteralPath %[3]s -Force -ErrorAction SilentlyContinue }",
		pid, q(exe), q(exe+".old"))
	cmd := proc.Hide(exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script))
	cmd.SysProcAttr.CreationFlags |= detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP
	return cmd
}
