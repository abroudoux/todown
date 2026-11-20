package core

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// osInhibitSleep holds a systemd idle inhibitor (nothing when
// systemd-inhibit is absent). The inhibited command ends by itself when
// todown exits.
func osInhibitSleep() (func(), error) {
	bin, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return nil, nil
	}
	script := fmt.Sprintf("while kill -0 %d 2>/dev/null; do sleep 30; done", os.Getpid())
	c := exec.Command(bin, "--what=idle", "--who=todown", "--why=téléchargements en cours", "--mode=block", "sh", "-c", script)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return func() {
		syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		c.Wait()
	}, nil
}

func osNotify(title, msg string) {
	if bin, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command(bin, title, msg).Run()
	}
}
