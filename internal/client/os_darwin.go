package client

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/reny1cao/baton/assets"
)

func hideWindow(*exec.Cmd) {}

// computerName is what the person sees in System Settings, such as "Mei's MacBook Air".
func computerName() string {
	name, _ := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output()
	return first(strings.TrimSpace(string(name)), hostName())
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// macOS shows a notification under the name and icon of the app that sends it,
// and opens that app when it is clicked. So the program puts itself in a small
// Baton.app, with tools every Mac has. That is also the one in the menu bar.

func popup(title, body string) error {
	if program, err := macApp(); err == nil {
		if quietly(program, append(os.Environ(), "BATON_TITLE="+title, "BATON_BODY="+body), "say") == nil {
			return nil
		}
	}
	// The app could not be made, or may not send any: send it as Script Editor.
	return quietly("osascript", os.Environ(), "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", "--", title, body)
}

func forgetPopups() {
	os.RemoveAll(appPath())
	if trial() {
		return
	}
	stopDesk()
	os.Remove(agentPath())
	for _, what := range []string{"WebKit", "Caches", "HTTPStorages"} { // what the page keeps
		os.RemoveAll(userHome("Library", what, BundleID))
	}
}

// appPath is where people and Spotlight look for apps. Someone's trial with a folder of its own keeps everything there.
func appPath() string {
	if trial() {
		return Home("Baton.app")
	}
	return userHome("Applications", "Baton.app")
}

func inside(app string, p ...string) string {
	return filepath.Join(append([]string{app, "Contents"}, p...)...)
}

// inApp is true for the copy of the program that is in the app.
func inApp() bool {
	exe, _ := os.Executable()
	return strings.Contains(exe, ".app/Contents/MacOS/")
}

const appRecipe = "3"
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

const appPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + BundleID + `</string>
<key>CFBundleName</key><string>Baton</string>
<key>CFBundleExecutable</key><string>Baton</string>
<key>CFBundleIconFile</key><string>baton</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
<key>CFBundleShortVersionString</key><string>1.%[1]d</string>
<key>CFBundleVersion</key><string>1.%[1]d</string>
<key>CFBundleDevelopmentRegion</key><string>en</string>
<key>CFBundleLocalizations</key><array><string>en</string><string>zh-Hans</string></array>
<key>LSMinimumSystemVersion</key><string>12.0</string>
<key>LSUIElement</key><true/>
<key>NSHighResolutionCapable</key><true/>
<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict></plist>
`

// macApp makes Baton.app from the program that is installed, unless this very one
// is there, and returns the program inside it.
func macApp() (string, error) {
	app := appPath()
	binary := inside(app, "MacOS", "Baton")
	from := program()
	if !exists(from) { // not installed: a build that somebody tries
		from, _ = os.Executable()
	}
	if inApp() {
		return os.Executable()
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(appRecipe + appPlist))
	h.Write(assets.ICNS)
	h.Write(data)
	mark := hex.EncodeToString(h.Sum(nil))
	if got, _ := os.ReadFile(inside(app, "Resources", "made-from.txt")); string(got) == mark && exists(binary) {
		return binary, nil
	}
	dir := filepath.Dir(app)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Built beside it and moved in, so nobody starts half an app.
	tmp, err := os.MkdirTemp(dir, ".baton-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	next := filepath.Join(tmp, "Baton.app")
	// macOS keeps showing the old icon of an app whose version did not change.
	n, _ := strconv.ParseInt(mark[:6], 16, 64)
	for _, f := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{inside(next, "Info.plist"), []byte(fmt.Sprintf(appPlist, n)), 0o644},
		{inside(next, "MacOS", "Baton"), data, 0o755},
		{inside(next, "Resources", "baton.icns"), assets.ICNS, 0o644},
		{inside(next, "Resources", "made-from.txt"), []byte(mark), 0o644},
	} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(f.path), 0o755), os.WriteFile(f.path, f.data, f.mode)); err != nil {
			return "", err
		}
	}
	if err := quietly("codesign", os.Environ(), "--force", "--sign", "-", next); err != nil {
		return "", err
	}
	os.RemoveAll(app)
	if err := os.Rename(next, app); err != nil {
		return "", err
	}
	os.RemoveAll(Home("Baton.app.old"))
	if old := Home("Baton.app"); old != app {
		os.RemoveAll(old) // where versions before 0.3 had it
	}
	// Tells macOS now. By itself it looks only after the first notification is out.
	_ = quietly(lsregister, os.Environ(), "-f", app)
	return binary, nil
}

const deskPlace = "Menu bar"

// ---- Always there -------------------------------------------------------------------

func agentPath() string { return userHome("Library", "LaunchAgents", BundleID+".plist") }

// It starts when the person logs in, and again if it fails. Whoever quits it has it gone until the next time.
const agentPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + BundleID + `</string>
<key>ProgramArguments</key><array><string>%s</string></array>
<key>AssociatedBundleIdentifiers</key><string>` + BundleID + `</string>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>30</integer>
<key>ProcessType</key><string>Interactive</string>
</dict></plist>
`

func gui() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func stopDesk() { _ = quietly("launchctl", os.Environ(), "bootout", gui()+"/"+BundleID) }

// startDesk puts Baton in the menu bar, from now on.
func startDesk() (bool, error) {
	if trial() {
		return false, nil // it must not take the place of the real one
	}
	program, err := macApp()
	if err != nil {
		return false, err
	}
	var safe strings.Builder
	_ = xml.EscapeText(&safe, []byte(program))
	if err := replaceFile(agentPath(), []byte(fmt.Sprintf(agentPlist, safe.String())), 0o644); err != nil {
		return false, err
	}
	stopDesk()
	// The old one may need a moment to be gone.
	for range 10 {
		if err = quietly("launchctl", os.Environ(), "bootstrap", gui(), agentPath()); err == nil {
			return true, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false, err
}

// showDesk opens the window under the menu bar. It is false when Baton is not there.
func showDesk() bool {
	if trial() || !exists(agentPath()) || !exists(appPath()) {
		return false
	}
	return quietly("open", os.Environ(), appPath()) == nil
}

func terminalColors() bool { return true }
