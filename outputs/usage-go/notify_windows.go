package main

import (
	"syscall"
	"unsafe"
)

const (
	notifyAdd     = 0
	notifyModify  = 1
	notifyDelete  = 2
	notifyInfo    = 0x10
	notifyIcon    = 0x2
	notifyTip     = 0x4
	notifyWarning = 0x2
	alertIconID   = 0x4155
	alertTimerID  = 5
)

var (
	shell           = syscall.NewLazyDLL("shell32.dll")
	alertIconActive bool
)

type notifyIconData struct {
	Size            uint32
	Window          uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Timeout         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GuidItem        [16]byte
	BalloonIcon     uintptr
}

func copyUTF16(destination []uint16, value string) {
	encoded, _ := syscall.UTF16FromString(value)
	copy(destination[:len(destination)-1], encoded)
}

func showSystemAlert(title, body string) {
	if launch == 0 {
		return
	}
	icon := u("LoadIconW", 0, 32516)
	notification := notifyIconData{
		Size:      uint32(unsafe.Sizeof(notifyIconData{})),
		Window:    launch,
		ID:        alertIconID,
		Flags:     notifyIcon | notifyTip | notifyInfo,
		Icon:      icon,
		InfoFlags: notifyWarning,
	}
	copyUTF16(notification.Tip[:], "AI Usage Tray")
	copyUTF16(notification.InfoTitle[:], title)
	copyUTF16(notification.Info[:], body)
	action := uintptr(notifyAdd)
	if alertIconActive {
		action = notifyModify
	}
	notifyProc := shell.NewProc("Shell_NotifyIconW")
	r, _, _ := notifyProc.Call(
		action,
		uintptr(unsafe.Pointer(&notification)),
	)
	if r == 0 && alertIconActive {
		// Explorer may have restarted and dropped the icon; retry with NIM_ADD.
		r, _, _ = notifyProc.Call(
			notifyAdd,
			uintptr(unsafe.Pointer(&notification)),
		)
	}
	if r == 0 {
		alertIconActive = false
		u("KillTimer", launch, alertTimerID)
		u("MessageBeep", 0x30)
		return
	}
	alertIconActive = true
	u("SetTimer", launch, alertTimerID, 12000, 0)
}

func removeSystemAlert() {
	if launch == 0 {
		return
	}
	u("KillTimer", launch, alertTimerID)
	if !alertIconActive {
		return
	}
	alertIconActive = false
	notification := notifyIconData{
		Size:   uint32(unsafe.Sizeof(notifyIconData{})),
		Window: launch,
		ID:     alertIconID,
	}
	shell.NewProc("Shell_NotifyIconW").Call(
		notifyDelete,
		uintptr(unsafe.Pointer(&notification)),
	)
}
