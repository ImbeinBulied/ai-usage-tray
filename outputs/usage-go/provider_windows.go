package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func codexCommand(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "codex.exe", "app-server")
	if cmd.Err != nil {
		// The Windows sign-in environment may lack Codex on PATH.
		installed := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "OpenAI", "Codex", "bin", "codex.exe")
		if info, err := os.Stat(installed); err == nil && !info.IsDir() {
			cmd = exec.CommandContext(ctx, installed, "app-server")
		}
	}
	hideCommandWindow(cmd)
	return cmd
}

func hideCommandWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func openCodeDataHome() string {
	return filepath.Join(os.Getenv("USERPROFILE"), ".local", "share")
}
