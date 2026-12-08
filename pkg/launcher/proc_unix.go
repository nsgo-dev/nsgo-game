//go:build !windows && !js && !wasm

package launcher

import (
	"os/exec"
	"syscall"
	"time"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	// Send SIGTERM to the entire process group first so child apps spawned by `go tool nsgo dev` exit cleanly.
	err := syscall.Kill(-pid, syscall.SIGTERM)
	if err != nil {
		return cmd.Process.Kill()
	}
	// Escalate to SIGKILL if the process group does not exit promptly.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}()
	return nil
}
