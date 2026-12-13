//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
	"time"
)

// Start launches cmd in its own process group so the whole tree can be stopped.
func Start(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}

// Alive reports whether the process group still exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(-pid, 0) == nil
}

// Stop sends SIGTERM to the process group, waits up to grace, then SIGKILLs it.
// It never touches unrelated processes because the group id equals the pid
// of the leader started by Start.
func Stop(pid int, grace time.Duration) error {
	if pid <= 0 {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	for i := 0; i < 25; i++ {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}
