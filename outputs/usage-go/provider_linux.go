package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

func codexCommand(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "codex", "app-server")
}

func hideCommandWindow(cmd *exec.Cmd) {}

func openCodeDataHome() string {
	if path := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(path) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share")
}
