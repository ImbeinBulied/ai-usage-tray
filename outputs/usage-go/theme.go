package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

type themeMode string

const (
	themeLight   themeMode = "light"
	themeDark    themeMode = "dark"
	themeWindows themeMode = "windows"
)

var themeChoice = themeLight
var darkTheme bool

func themeFile() string { return filepath.Join(filepath.Dir(positionFile), "theme.txt") }

func loadTheme() {
	if bytes, err := os.ReadFile(themeFile()); err == nil {
		switch saved := themeMode(strings.TrimSpace(string(bytes))); saved {
		case themeLight, themeDark, themeWindows:
			themeChoice = saved
		}
	}
	updateTheme()
}

func windowsUsesDarkApps() bool {
	var key syscall.Handle
	path := wide("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize")
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	var value, kind uint32
	size := uint32(unsafe.Sizeof(value))
	err := syscall.RegQueryValueEx(key, wide("AppsUseLightTheme"), nil, &kind, (*byte)(unsafe.Pointer(&value)), &size)
	return err == nil && kind == syscall.REG_DWORD && size == 4 && value == 0
}

func setTheme(choice themeMode) {
	themeChoice = choice
	path := themeFile()
	if os.MkdirAll(filepath.Dir(path), 0700) == nil {
		_ = os.WriteFile(path, []byte(choice), 0600)
	}
	updateTheme()
}

func updateTheme() {
	next := themeChoice == themeDark || (themeChoice == themeWindows && windowsUsesDarkApps())
	if next == darkTheme {
		return
	}
	darkTheme = next
	if next {
		paper, ink, muted = rgb(32, 34, 35), rgb(223, 225, 222), rgb(182, 185, 181)
		rule, track = rgb(80, 84, 82), rgb(59, 63, 61)
		over, under = rgb(198, 161, 147), rgb(155, 198, 159)
		panel = rgb(36, 38, 37)
	} else {
		paper, ink, muted = rgb(245, 237, 221), rgb(38, 37, 31), rgb(87, 81, 66)
		rule, track = rgb(185, 173, 149), rgb(222, 210, 186)
		over, under = rgb(139, 56, 30), rgb(39, 101, 59)
		panel = rgb(240, 232, 214)
	}
	repaint()
}

func onPaceColor() color {
	if darkTheme {
		return rgb(158, 199, 243)
	}
	return rgb(39, 84, 137)
}
func deepSeekAccent() color {
	switch period {
	case "Peak":
		return rgb(220, 74, 76)
	case "Off-peak":
		return rgb(156, 162, 159)
	default:
		return soft
	}
}
