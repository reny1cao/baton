package client

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// BundleID is Baton's name for macOS and Windows, which show notifications under the app that sends them.
const BundleID = "io.github.reny1cao.baton"

func quietly(name string, env []string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	hideWindow(cmd)
	return cmd.Run()
}

// Popup shows a desktop notification. It is false when this computer could not.
// The text comes from other people, so it is passed as data and never as part of a command.
func Popup(title, body string) bool { return onScreen(title, body) == nil }

var onScreen = popup // tests put their own here

// PopupHelp says what to do when the test notification did not appear.
func PopupHelp() string {
	switch runtime.GOOS {
	case "darwin":
		return "The first time, macOS asks whether Baton may send notifications: choose Allow. If you saw neither, turn on Baton in System Settings > Notifications, and check that no Focus such as Do Not Disturb is on."
	case "windows":
		return "If not, turn on Baton in Settings > System > Notifications, and check that Do not disturb is off."
	}
	return "If not, check that notifications are on and that Do Not Disturb is off."
}

func popupLinux(title, body string) error {
	body = strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(body)
	return quietly("notify-send", desktopEnv(), "--app-name=Baton", "--", title, body)
}

// InApp is true for the copy of this program that is in Baton.app. Started without a word, it is the one in the menu bar.
func InApp() bool { return inApp() }
