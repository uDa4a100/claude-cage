//go:build windows

package proc

import (
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Start launches cmd. Windows has no POSIX process groups; Stop uses taskkill /T.
func Start(cmd *exec.Cmd) error {
	return cmd.Start()
}

// Alive reports whether the pid is still present.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/NH").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), strconv.Itoa(pid))
}

// Stop terminates the process tree.
func Stop(pid int, grace time.Duration) error {
	if pid <= 0 {
		return nil
	}
	_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T").Run()
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
	for i := 0; i < 25; i++ {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}
