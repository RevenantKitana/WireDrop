//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideChildWindow ẩn cửa sổ console của tiến trình con (như cloudflared.exe) khi chạy dưới GUI app
func hideChildWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
