package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func codexCommand(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "codex.exe", "app-server")
	if cmd.Err != nil {
		// The Windows sign-in environment may lack Codex on PATH.
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			installed := filepath.Join(localAppData, "Programs", "OpenAI", "Codex", "bin", "codex.exe")
			if info, err := os.Stat(installed); err == nil && !info.IsDir() {
				cmd = exec.CommandContext(ctx, installed, "app-server")
			}
		}
	}
	hideCommandWindow(cmd)
	return cmd
}

func hideCommandWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func openCodeDataHome() string {
	if path := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); filepath.IsAbs(path) {
		return path
	}
	if home := strings.TrimSpace(os.Getenv("USERPROFILE")); home != "" {
		dir := filepath.Join(home, ".local", "share")
		if _, err := os.Stat(filepath.Join(dir, "opencode", "auth.json")); err == nil {
			return dir
		}
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			if _, err := os.Stat(filepath.Join(localAppData, "opencode", "auth.json")); err == nil {
				return localAppData
			}
		}
		return dir
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		return localAppData
	}
	return ""
}
