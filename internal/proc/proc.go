// Package proc prepares the external programs todown runs (ffmpeg, ffprobe).
package proc

import "os/exec"

// Hide keeps cmd from opening a console window. On Windows the host runs
// without a console, so each console program it starts would get its own
// window; elsewhere it does nothing.
func Hide(cmd *exec.Cmd) *exec.Cmd {
	hide(cmd)
	return cmd
}
