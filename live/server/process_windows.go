//go:build windows

package server

import (
	"os/exec"
	"strconv"
)

func prepare(*exec.Cmd) {}

// killTree uses taskkill, which walks the tree the way the Windows API
// documents; a plain Process.Kill would leave FXServer's children running.
func killTree(cmd *exec.Cmd) error {
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
