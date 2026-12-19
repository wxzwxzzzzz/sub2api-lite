//go:build !linux

package service

import "os/exec"

func prepareLoginProcess(*exec.Cmd) func() { return func() {} }
