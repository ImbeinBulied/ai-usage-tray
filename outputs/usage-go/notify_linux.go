package main

import (
	"os/exec"

	"github.com/godbus/dbus/v5"
)

func showSystemAlert(title, body string) {
	go func() {
		connection, err := dbus.SessionBus()
		if err == nil {
			notifications := connection.Object(
				"org.freedesktop.Notifications",
				"/org/freedesktop/Notifications",
			)
			call := notifications.Call(
				"org.freedesktop.Notifications.Notify",
				0,
				"AI Usage Tray",
				uint32(0),
				"dialog-information",
				title,
				body,
				[]string{},
				map[string]dbus.Variant{
					"urgency": dbus.MakeVariant(byte(1)),
				},
				int32(8000),
			)
			if call.Err == nil {
				return
			}
		}
		_ = exec.Command("notify-send", "-a", "AI Usage Tray", title, body).Run()
	}()
}
