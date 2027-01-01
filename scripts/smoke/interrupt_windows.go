package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// prepareInterrupt puts the process in its own group, so that interrupt does
// not reach this program too.
func prepareInterrupt(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// interrupt sends Ctrl+Break, because Windows cannot send Ctrl+C to one group.
// Go programs receive both as os.Interrupt.
func interrupt(cmd *exec.Cmd) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
}
