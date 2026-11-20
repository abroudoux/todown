package core

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// osInhibitSleep runs caffeinate -i (idle sleep only); -w makes it stop by
// itself when todown exits.
func osInhibitSleep() (func(), error) {
	c := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := c.Start(); err != nil {
		return nil, err
	}
	return func() {
		c.Process.Kill()
		c.Wait()
	}, nil
}

func osNotify(title, msg string) {
	esc := func(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) }
	script := fmt.Sprintf(`display notification "%s" with title "%s"`, esc(msg), esc(title))
	_ = exec.Command("osascript", "-e", script).Run()
}
