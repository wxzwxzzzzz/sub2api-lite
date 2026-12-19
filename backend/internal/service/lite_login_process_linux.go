package service

import (
	"os/exec"
	"syscall"
)

// Xvnc inherits the worker's process group. If Node crashes or ignores its
// shutdown deadline, terminate that group after Wait without touching siblings.
func prepareLoginProcess(cmd *exec.Cmd) func() {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
