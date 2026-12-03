package uninstall

import (
	"os"
	"os/exec"

	"github.com/abroudoux/todown/internal/proc"
)

const createNewProcessGroup = 0x00000200 // CREATE_NEW_PROCESS_GROUP

// removeApp hands the removal of the running exe to a hidden cmd, detached,
// which deletes it a few seconds later, once todown has quit: Windows does
// not delete a running program.
func removeApp(exe string) error {
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = "cmd.exe"
	}
	cmd := proc.Hide(exec.Command(shell))
	// Raw command line: Go's quoting of arguments is not cmd's.
	cmd.SysProcAttr.CmdLine = `cmd /c ping -n 4 127.0.0.1 >nul & del /f /q "` + exe + `"`
	cmd.SysProcAttr.CreationFlags |= createNewProcessGroup
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
