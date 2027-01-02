package main

import (
	"context"
	"os/exec"
	"time"

	"github.com/godbus/dbus/v5"
)

func showSystemAlert(title, body string) {
	go func() {
		dbusCtx, dbusCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dbusCancel()
		connection, err := dbus.SessionBus()
		if err == nil {
			notifications := connection.Object(
				"org.freedesktop.Notifications",
				"/org/freedesktop/Notifications",
			)
			call := notifications.CallWithContext(
				dbusCtx,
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
		cmdCtx, cmdCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cmdCancel()
		cmd := exec.CommandContext(cmdCtx, "notify-send", "-a", "AI Usage Tray", "--", title, body)
		cmd.WaitDelay = 2 * time.Second
		_ = cmd.Run()
	}()
}
