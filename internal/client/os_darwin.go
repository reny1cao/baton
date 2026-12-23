package client

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/reny1cao/baton/assets"
)

func hideWindow(*exec.Cmd) {}
func forgetPopups()        {}

// computerName is what the person sees in System Settings, such as "Mei's MacBook Air".
func computerName() string {
	name, _ := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output()
	return first(strings.TrimSpace(string(name)), hostName())
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func parentArgs() (args []string) {
	pid := os.Getppid()
	for range 3 {
		out, err := exec.Command("/bin/ps", "-o", "ppid=,command=", "-p", strconv.Itoa(pid)).Output()
		f := strings.Fields(string(out))
		if err != nil || len(f) < 2 {
			return
		}
		args = append(args, f[1:]...)
		pid, _ = strconv.Atoi(f[0])
	}
	return
}

// macOS shows a notification under the name and icon of the app that sends it.
// A plain `osascript` counts as Script Editor, so this makes a tiny Baton.app
// with tools every Mac has. It does one thing and is not running in between.

func popup(title, body string) error {
	if program, err := macApp(Home()); err == nil {
		if quietly(program, append(os.Environ(), "BATON_TITLE="+title, "BATON_BODY="+body)) == nil {
			return nil
		}
	}
	// The app could not be made: send it as Script Editor.
	return quietly("osascript", os.Environ(), "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", "--", title, body)
}

// The text comes from other people, so it arrives as data, in variables.
// Without a title there is nothing to say: that is a click on an old notification.
const appScript = `ObjC.import('Foundation')
function run() {
  const get = (k) => { const v = $.NSProcessInfo.processInfo.environment.objectForKey(k); return v.isNil() ? '' : v.js }
  if (!get('BATON_TITLE')) return
  const app = Application.currentApplication()
  app.includeStandardAdditions = true
  app.displayNotification(get('BATON_BODY'), { withTitle: get('BATON_TITLE') })
}
`
const appRecipe = "2"
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// macApp makes Baton.app in dir, unless this very one is there, and returns the
// program inside it. It is made again only when something changed: macOS may ask
// for permission once more after that.
func macApp(dir string) (string, error) {
	h := sha256.New()
	h.Write([]byte(appRecipe + appScript))
	h.Write(assets.ICNS)
	mark := hex.EncodeToString(h.Sum(nil))
	in := func(root string, p ...string) string {
		return filepath.Join(append([]string{root, "Contents"}, p...)...)
	}
	app := filepath.Join(dir, "Baton.app")
	program := in(app, "MacOS", "applet")
	if got, _ := os.ReadFile(in(app, "Resources", "made-from.txt")); string(got) == mark && exists(program) {
		return program, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Built beside it and moved in, so nobody starts half an app.
	tmp, err := os.MkdirTemp(dir, "app-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	next := filepath.Join(tmp, "Baton.app")
	run := func(name string, args ...string) {
		if err == nil {
			err = quietly(name, os.Environ(), args...)
		}
	}
	write := func(path string, data []byte) {
		if err == nil {
			err = os.WriteFile(path, data, 0o644)
		}
	}
	write(filepath.Join(tmp, "notify.js"), []byte(appScript))
	run("osacompile", "-l", "JavaScript", "-o", next, filepath.Join(tmp, "notify.js"))
	plist := in(next, "Info.plist")
	run("plutil", "-replace", "CFBundleIdentifier", "-string", BundleID, plist)
	// macOS keeps showing the old icon of an app whose version did not change.
	n, _ := strconv.ParseInt(mark[:6], 16, 64)
	for _, key := range []string{"CFBundleShortVersionString", "CFBundleVersion"} {
		run("plutil", "-replace", key, "-string", fmt.Sprintf("1.%d", n), plist)
	}
	run("plutil", "-replace", "LSUIElement", "-bool", "true", plist) // no Dock icon while it runs
	// The script icon is also in a catalog, which would win over ours.
	if catalog := in(next, "Resources", "Assets.car"); err == nil && exists(catalog) {
		run("plutil", "-remove", "CFBundleIconName", plist)
		os.Remove(catalog)
	}
	write(in(next, "Resources", "applet.icns"), assets.ICNS)
	write(in(next, "Resources", "made-from.txt"), []byte(mark))
	run("codesign", "--force", "--sign", "-", next)
	if err != nil {
		return "", err
	}
	os.RemoveAll(app)
	if err := os.Rename(next, app); err != nil {
		return "", err
	}
	// Tells macOS now. By itself it looks only after the first notification is out.
	_ = quietly(lsregister, os.Environ(), "-f", app)
	return program, nil
}

func terminalColors() bool { return true }
