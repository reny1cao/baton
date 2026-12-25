package client

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/reny1cao/baton/assets"
)

// Baton beside the clock: its icon with the number of messages on it, and over it
// the conversations, in the web page window that Windows has (WebView2). Windows
// wants all of it to be done by one thread. What others need done goes through onMain.

func init() {
	if inApp() || len(os.Args) > 1 && os.Args[1] == "desk" {
		runtime.LockOSThread()
	}
}

const (
	deskClass = "BatonDesk"

	wmDestroy, wmActivate, wmClose, wmNCCalcSize, wmContextMenu, wmTimer, wmDPIChanged = 0x2, 0x6, 0x10, 0x83, 0x7B, 0x113, 0x2E0

	wmTray, wmRun, wmShow, wmQuit = 0x8001, 0x8002, 0x8003, 0x8004
)

type desk struct {
	*deskApp
	open atomic.Bool // the window

	// Only the first thread touches these.
	window            windows.HWND
	control, page     *com   // the web page window, and what is in it. nil when Windows has none
	loaded, out       bool   // the conversations are there; this computer is signed out
	going             uint64 // the last way to a page that WebView2 began, by its number. 0 when it ended
	want              string // the page to open once there is a connection
	starts            bool   // the page's window is on its way
	then              func() // what waits for it
	hidden            time.Time
	shown             int // the number on the icon
	taskbar, scale    uint32
	icons             map[[2]int]uintptr
	kept              []any // what Windows holds on to, and Go does not see
	noteTitle, noteOf string

	todoMu sync.Mutex
	todo   []func()
}

type (
	wndClass struct {
		size, style            uint32
		proc                   uintptr
		more, extra            int32
		instance, icon, cursor windows.Handle
		back                   uintptr
		menu, name             *uint16
		small                  windows.Handle
	}
	winPoint struct{ X, Y int32 }
	winRect  struct{ L, T, R, B int32 }
	message  struct {
		window  windows.HWND
		what    uint32
		w, l    uintptr
		at      uint32
		where   winPoint
		private uint32
	}
	notifyIcon struct {
		size                uint32
		window              windows.HWND
		id, flags, callback uint32
		icon                uintptr
		tip                 [128]uint16
		state, stateMask    uint32
		info                [256]uint16
		version             uint32
		title               [64]uint16
		infoFlags           uint32
		item                windows.GUID
		balloon             uintptr
	}
	monitorInfo struct {
		size      uint32
		all, work winRect
		flags     uint32
	}
)

func user(name string, a ...uintptr) uintptr {
	r, _, _ := user32.NewProc(name).Call(a...)
	return r
}

// onMain runs f on the first thread, soon.
func (d *desk) onMain(f func()) {
	d.todoMu.Lock()
	d.todo = append(d.todo, f)
	d.todoMu.Unlock()
	user("PostMessageW", uintptr(d.window), wmRun, 0, 0)
}

// otherDesk is the window of the Baton that runs already.
func otherDesk() windows.HWND {
	return windows.HWND(user("FindWindowW", uintptr(unsafe.Pointer(wide(deskClass))), 0))
}

func tellDesk(what uintptr) bool {
	w := otherDesk()
	if w == 0 {
		return false
	}
	user("AllowSetForegroundWindow", ^uintptr(0))
	return user("PostMessageW", uintptr(w), what, 0, 0) != 0
}

// RunDesk is the app beside the clock. It returns when the person quits it.
func RunDesk(version string) error {
	if tellDesk(wmShow) {
		return nil
	}
	if f, err := os.Create(Home("desk.log")); err == nil { // it has no terminal
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
		os.Stderr = f
	}
	user("SetProcessDpiAwarenessContext", ^uintptr(3)) // sharp on every screen
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && int32(err.(syscall.Errno)) < 0 {
		return err
	}
	_, _, _ = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID").Call(uintptr(unsafe.Pointer(wide(BundleID))))
	lang, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	shared, err := newDesk(len(lang) > 0 && strings.HasPrefix(lang[0], "zh"))
	if err != nil {
		return err
	}
	defer register(version)()
	d := &desk{deskApp: shared, shown: -1, icons: map[[2]int]uintptr{}, want: "/"}
	d.on = d
	if err := d.build(); err != nil {
		return err
	}
	if err := d.registerToasts(); err != nil {
		fmt.Fprintln(os.Stderr, "notifications:", err)
	}
	if err := d.browser(); err != nil {
		fmt.Fprintln(os.Stderr, "no page here:", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go d.follow(ctx)
	if first := Home("desk-seen"); !exists(first) {
		// Nobody looks for a new icon there, so the first time it shows itself.
		_ = writePrivate(first, nil)
		time.AfterFunc(1500*time.Millisecond, func() { d.onMain(func() { d.show("") }) })
	}
	var m message
	for int32(user("GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0)) > 0 {
		user("TranslateMessage", uintptr(unsafe.Pointer(&m)))
		user("DispatchMessageW", uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (d *desk) build() error {
	var instance windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &instance)
	class := wndClass{style: 0x20000, proc: syscall.NewCallback(d.happens), instance: instance, cursor: windows.Handle(user("LoadCursorW", 0, 32512)), name: wide(deskClass)}
	class.size = uint32(unsafe.Sizeof(class))
	if user("RegisterClassExW", uintptr(unsafe.Pointer(&class))) == 0 {
		return errors.New("Windows did not take the window")
	}
	d.kept = append(d.kept, &class)
	// A window without a title and without a place in the taskbar, over the others.
	const popup, frame, tool, top = 0x80000000, 0x00040000, 0x80, 0x8
	d.window = windows.HWND(user("CreateWindowExW", tool|top, uintptr(unsafe.Pointer(class.name)), uintptr(unsafe.Pointer(wide("Baton"))), popup|frame, 0, 0, deskWidth, deskHeight, 0, 0, uintptr(instance), 0))
	if d.window == 0 {
		return errors.New("Windows did not make the window")
	}
	round, night := uint32(2), uint32(0)
	if dark() {
		night = 1
	}
	_, _, _ = dwmapi.NewProc("DwmSetWindowAttribute").Call(uintptr(d.window), 33, uintptr(unsafe.Pointer(&round)), 4)
	_, _, _ = dwmapi.NewProc("DwmSetWindowAttribute").Call(uintptr(d.window), 20, uintptr(unsafe.Pointer(&night)), 4)
	d.taskbar = uint32(user("RegisterWindowMessageW", uintptr(unsafe.Pointer(wide("TaskbarCreated")))))
	d.stand(0)
	return nil
}

// dark says whether the person has apps dark.
func dark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// happens is what Windows tells the window.
func (d *desk) happens(w windows.HWND, what uint32, wp, lp uintptr) uintptr {
	switch what {
	case wmRun:
		d.todoMu.Lock()
		todo := d.todo
		d.todo = nil
		d.todoMu.Unlock()
		for _, f := range todo {
			f()
		}
		return 0
	case wmShow:
		d.show("")
		return 0
	case wmQuit:
		user("DestroyWindow", uintptr(w))
		return 0
	case wmTray:
		switch lp & 0xffff {
		case 0x400, 0x401: // a click, or Enter on it
			// The click itself took the window away, if it was there.
			if !d.open.Load() && time.Since(d.hidden) > 300*time.Millisecond {
				d.show("") // where the person left it
			}
		case wmContextMenu:
			d.menu(int32(int16(wp)), int32(int16(wp>>16)))
		}
		return 0
	case wmNCCalcSize:
		if wp != 0 {
			return 0 // no frame: the page is all of it
		}
	case wmActivate:
		if wp&0xffff == 0 {
			user("SetTimer", uintptr(w), 1, 60, 0)
		} else if d.control != nil {
			_ = d.control.call(12, 0)
		}
		return 0
	case wmTimer:
		if wp == 2 {
			d.besides()
			return 0
		}
		user("KillTimer", uintptr(w), 1)
		// A window of its own, such as the one to choose a file, is no reason to go.
		if now := user("GetForegroundWindow"); now != uintptr(w) && user("GetAncestor", now, 3) != uintptr(w) {
			d.hide()
		}
		return 0
	case wmClose:
		d.hide()
		return 0
	case wmDestroy:
		d.notifyIcon(2, 0)
		user("PostQuitMessage", 0)
		return 0
	case d.taskbar:
		if what != 0 { // the taskbar was started again, and has forgotten everything
			n := d.shown
			d.shown = -1
			d.stand(n)
			return 0
		}
	}
	return user("DefWindowProcW", uintptr(w), uintptr(what), wp, lp)
}

func (d *desk) menu(x, y int32) {
	m := user("CreatePopupMenu")
	defer user("DestroyMenu", m)
	user("AppendMenuW", m, 0, 1, uintptr(unsafe.Pointer(wide(d.say("Open in the browser", "在浏览器里打开")))))
	user("AppendMenuW", m, 0x800, 0, 0)
	user("AppendMenuW", m, 0, 2, uintptr(unsafe.Pointer(wide(d.say("Quit Baton", "退出 Baton")))))
	user("SetForegroundWindow", uintptr(d.window)) // or it stays when the person clicks elsewhere
	switch user("TrackPopupMenu", m, 0x100|0x20|0x2, uintptr(x), uintptr(y), 0, uintptr(d.window), 0) {
	case 1:
		d.inBrowser()
	case 2:
		user("DestroyWindow", uintptr(d.window))
	}
}

func (d *desk) inBrowser() {
	go func() { _ = d.b.Open(context.Background(), func(string, ...any) {}) }()
}

// ---- The window ------------------------------------------------------------------------

// place is where the window goes: over the icon, inside the screen that it is on.
func (d *desk) place() (at winRect, scale uint32) {
	type which struct {
		size   uint32
		window windows.HWND
		id     uint32
		item   windows.GUID
	}
	icon := which{window: d.window, id: 1}
	icon.size = uint32(unsafe.Sizeof(icon))
	var r winRect
	_, _, _ = shell32.NewProc("Shell_NotifyIconGetRect").Call(uintptr(unsafe.Pointer(&icon)), uintptr(unsafe.Pointer(&r)))
	center := winPoint{(r.L + r.R) / 2, (r.T + r.B) / 2}
	screen := user("MonitorFromPoint", *(*uintptr)(unsafe.Pointer(&center)), 2)
	if r == (winRect{}) {
		screen = user("MonitorFromPoint", 0, 1)
	}
	m := monitorInfo{}
	m.size = uint32(unsafe.Sizeof(m))
	user("GetMonitorInfoW", screen, uintptr(unsafe.Pointer(&m)))
	var y uint32
	_, _, _ = shcore.NewProc("GetDpiForMonitor").Call(screen, 0, uintptr(unsafe.Pointer(&scale)), uintptr(unsafe.Pointer(&y)))
	scale = max(scale, 96)
	px := func(n int32) int32 { return n * int32(scale) / 96 }
	gap := px(12)
	w, h := px(deskWidth), min(px(deskHeight), m.work.B-m.work.T-2*gap)
	if r == (winRect{}) {
		center = winPoint{m.work.R, m.work.B}
	}
	at.L = max(m.work.L+gap, min(center.X-w/2, m.work.R-w-gap))
	if at.T = m.work.B - h - gap; center.Y < (m.all.T+m.all.B)/2 {
		at.T = m.work.T + gap
	}
	at.R, at.B = at.L+w, at.T+h
	return
}

func (d *desk) show(to string) {
	if d.page == nil {
		if d.then = func() { d.show(to) }; !d.starts { // Windows has no page window here
			d.then = nil
			d.inBrowser()
		}
		return
	}
	switch {
	case !d.loaded && !d.out:
		if to = first(to, d.want, "/"); d.going == 0 || to != d.want {
			d.load(to)
		}
	case d.loaded && to != "":
		at, _ := json.Marshal(to)
		_ = d.page.call(29, uintptr(unsafe.Pointer(wide(fmt.Sprintf("window.baton?baton.open(%[1]s):location.href=%[1]s", at)))), 0)
	}
	r, _ := d.place()
	user("SetWindowPos", uintptr(d.window), ^uintptr(0), uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), 0x20)
	d.fill()
	_ = d.control.call(4, 1)
	d.open.Store(true)
	user("ShowWindow", uintptr(d.window), 5)
	user("SetForegroundWindow", uintptr(d.window))
	_ = d.control.call(12, 0)
	user("GetAsyncKeyState", 1) // forgets the click that brought it
	user("SetTimer", uintptr(d.window), 2, 100, 0)
}

// besides takes the window away at a click elsewhere, also when Windows did not let it
// come to the front. Then nothing says that it lost its place there.
func (d *desk) besides() {
	if !d.open.Load() || user("GetForegroundWindow") == uintptr(d.window) {
		user("KillTimer", uintptr(d.window), 2)
		return
	}
	var at winPoint
	var r winRect
	user("GetCursorPos", uintptr(unsafe.Pointer(&at)))
	user("GetWindowRect", uintptr(d.window), uintptr(unsafe.Pointer(&r)))
	if in := at.X >= r.L && at.X < r.R && at.Y >= r.T && at.Y < r.B; !in && user("GetAsyncKeyState", 1)&0xffff != 0 {
		d.hide()
	}
}

func (d *desk) hide() {
	if !d.open.Load() {
		return
	}
	d.open.Store(false)
	d.hidden = time.Now()
	user("ShowWindow", uintptr(d.window), 0)
	if d.control != nil {
		_ = d.control.call(4, 0)
	}
}

func (d *desk) looking() bool { return d.open.Load() }

func (d *desk) idle() time.Duration {
	last := struct{ size, at uint32 }{size: 8}
	if user("GetLastInputInfo", uintptr(unsafe.Pointer(&last))) == 0 {
		return 0
	}
	now, _, _ := kernel32.NewProc("GetTickCount").Call()
	return time.Duration(uint32(now)-last.at) * time.Millisecond
}

// fill makes the page as large as the window.
func (d *desk) fill() {
	if d.control == nil {
		return
	}
	var r winRect
	user("GetClientRect", uintptr(d.window), uintptr(unsafe.Pointer(&r)))
	if runtime.GOARCH == "arm64" { // there it is handed over itself, and not where it is
		x := *(*[2]uintptr)(unsafe.Pointer(&r))
		_ = d.control.call(6, x[0], x[1])
	} else {
		_ = d.control.call(6, uintptr(unsafe.Pointer(&r)))
	}
}

// pageWindow is the part of WebView2 that starts it, in the version that is installed. This is
// all that Microsoft's own loader does: https://github.com/jchv/OpenWebView2Loader
func pageWindow() string {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, `Software\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`, registry.READ|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		dir, _, _ := k.GetStringValue("EBWebView")
		_ = k.Close()
		if dll := filepath.Join(dir, "EBWebView", arch, "EmbeddedBrowserWebView.dll"); filepath.IsAbs(dll) && exists(dll) {
			return dll
		}
	}
	return ""
}

// browser starts the page. It is there a moment later.
func (d *desk) browser() error {
	at := pageWindow()
	if at == "" {
		return errors.New("WebView2 is not installed")
	}
	start := windows.NewLazyDLL(at).NewProc("CreateWebViewEnvironmentWithOptionsInternal")
	if err := start.Find(); err != nil {
		return err
	}
	ready := func(what string, err error) {
		if d.starts = false; err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		}
		if f := d.then; f != nil {
			d.then = nil
			f()
		}
	}
	d.starts = true
	code, _, _ := start.Call(1, 0, uintptr(unsafe.Pointer(wide(Home("window")))), 0, on(func(code uintptr, made *com) {
		if made == nil {
			ready("page", cmp.Or(failed(code), errors.New("Windows gave none")))
			return
		}
		if err := made.call(3, uintptr(d.window), on(func(code uintptr, control *com) {
			if control == nil {
				ready("page window", cmp.Or(failed(code), errors.New("Windows gave none")))
				return
			}
			_ = control.call(1)
			ready("page", d.furnish(control))
		})); err != nil {
			ready("page window", err)
		}
	}))
	if err := failed(code); err != nil {
		d.starts = false
		return err
	}
	return nil
}

func (d *desk) furnish(control *com) error {
	var page *com
	if err := control.call(25, uintptr(unsafe.Pointer(&page))); err != nil {
		return err
	}
	// No white flash at night: until the page is there, it has the colour it will have.
	if more, err := control.as("C979903E-D4CA-4228-92EB-47EE3FA96EAB"); err == nil {
		color := uint32(0xffffffff)
		if dark() {
			color = 0x121314ff // of app.css
		}
		_ = more.call(27, uintptr(color))
		more.release()
	}
	var set *com
	if err := page.call(3, uintptr(unsafe.Pointer(&set))); err != nil {
		return err
	}
	_, _ = set.call(10, 0), set.call(12, 0) // no address at the bottom, no tools for developers
	if more, err := set.as("EE9A0F68-F46C-4E32-AC23-EF8CAC224D2A"); err == nil {
		_ = more.call(22, uintptr(unsafe.Pointer(wide(more.text(21)+" BatonDesk"))))
		more.release()
	}
	if more, err := set.as("FDB5AB74-AF33-4854-84F0-0A631DEB5EBA"); err == nil {
		_ = more.call(24, 0) // no printing, no reloading
		more.release()
	}
	set.release()

	var token int64
	tokenAt := uintptr(unsafe.Pointer(&token))
	leaves := func(to string) bool {
		if away, _ := d.outside(to); !away {
			return false
		}
		d.elsewhere(to)
		return true
	}
	_ = page.call(7, on(func(_ uintptr, e *com) { // it goes to another address
		if leaves(e.text(3)) {
			_ = e.call(8, 1)
			return
		}
		_ = e.call(9, uintptr(unsafe.Pointer(&d.going)))
	}), tokenAt)
	_ = page.call(44, on(func(_ uintptr, e *com) { // in a window of its own, which is the browser
		if to := e.text(3); !leaves(to) && strings.HasPrefix(to, d.b.Config.URL) {
			d.elsewhere(to)
		}
		_ = e.call(6, 1)
	}), tokenAt)
	_ = page.call(15, on(func(_ uintptr, e *com) { // it is there, or not
		var fine, why int32
		var which uint64
		_, _, _ = e.call(3, uintptr(unsafe.Pointer(&fine))), e.call(4, uintptr(unsafe.Pointer(&why))), e.call(5, uintptr(unsafe.Pointer(&which)))
		if which != d.going {
			return
		}
		if d.going = 0; fine == 0 && (why == 9 || why == 14) {
			return // another page was asked for. To say something here would stop that one, and so on for ever
		} else if fine == 0 {
			fmt.Fprintln(os.Stderr, "page:", page.text(4), "did not open, WebView2 says", why)
		}
		_, home := d.outside(page.text(4))
		if d.loaded = fine != 0 && home && !d.out; fine == 0 && !d.out {
			d.note(d.say("No connection", "没有网络"), d.say("Nothing is lost. This comes back by itself.", "什么都没有丢。有了网络，这里会自己恢复。"))
		}
	}), tokenAt)
	_ = page.call(34, on(func(_ uintptr, e *com) { d.told(e.text(4)) }), tokenAt)
	_ = page.call(25, on(func(_ uintptr, e *com) { // the page crashed
		var kind int32
		_ = e.call(3, uintptr(unsafe.Pointer(&kind)))
		if d.loaded = false; kind == 0 {
			fmt.Fprintln(os.Stderr, "the page ended, so Baton starts again")
			user("DestroyWindow", uintptr(d.window)) // the new one looks for it
			_ = exec.Command(appPath()).Start()
			os.Exit(1)
		} else if kind == 1 {
			d.load(first(d.want, "/"))
		}
	}), tokenAt)

	// This computer is signed in already, and so is its page. The cookie has no end date, and such a one is never written down.
	home, _ := url.Parse(d.b.Config.URL)
	var cookies *com
	if more, err := page.as("9E8F0CF8-E670-4B5E-B2BC-73E061E3184C"); err != nil {
		return err
	} else if err := more.call(66, uintptr(unsafe.Pointer(&cookies))); err != nil {
		return err
	}
	for name, value := range map[string]string{"baton": d.login(), "lang": d.say("en", "zh")} {
		var c *com
		if err := cookies.call(3, uintptr(unsafe.Pointer(wide(name))), uintptr(unsafe.Pointer(wide(value))), uintptr(unsafe.Pointer(wide(home.Hostname()))), uintptr(unsafe.Pointer(wide("/"))), uintptr(unsafe.Pointer(&c))); err != nil {
			return err
		}
		if _ = c.call(13, 1); name == "baton" { // SameSite=Lax
			_ = c.call(11, 1)
			if home.Scheme == "https" {
				_ = c.call(15, 1)
			}
		}
		if err := cookies.call(6, uintptr(unsafe.Pointer(c))); err != nil {
			return err
		}
	}
	d.control, d.page = control, page
	d.fill()
	_ = control.call(4, 0)
	if d.out {
		d.note(d.noteTitle, d.noteOf)
	} else {
		d.load(d.want) // before the first click, so that the click shows it at once
	}
	return nil
}

// told is what the page has to say, see site.js.
func (d *desk) told(what string) {
	var x []any
	if json.Unmarshal([]byte(what), &x) != nil || len(x) == 0 {
		return
	}
	switch x[0] {
	case "hide":
		d.hide()
	case "count":
		if n, ok := x[len(x)-1].(float64); ok {
			d.stand(int(n))
		}
	}
}

func (d *desk) load(to string) {
	if d.want, d.loaded = to, false; d.page != nil {
		if err := d.page.call(5, uintptr(unsafe.Pointer(wide(d.b.Config.URL+to)))); err != nil {
			fmt.Fprintln(os.Stderr, "page:", err)
		}
	}
}

func (d *desk) note(title, body string) {
	if d.noteTitle, d.noteOf = title, body; d.page != nil {
		_ = d.page.call(6, uintptr(unsafe.Pointer(wide(notePage(title, body)))))
	}
}

// elsewhere opens what belongs in the browser, the mail app or Claude Code.
func (d *desk) elsewhere(to string) {
	_ = windows.ShellExecute(0, wide("open"), wide(to), nil, nil, windows.SW_SHOWNORMAL)
	d.hide()
}

// ---- The icon ----------------------------------------------------------------------------

func (d *desk) count(n int) { d.onMain(func() { d.stand(n) }) }

func (d *desk) stand(n int) {
	if n < 0 || n == d.shown {
		return // without a connection the last number is the best there is
	}
	what := uint32(1)
	if d.shown < 0 {
		what = 0
	}
	d.shown = n
	d.notifyIcon(what, n)
}

// notifyIcon puts the icon there (0), changes it (1) or takes it away (2).
func (d *desk) notifyIcon(what uint32, n int) {
	x := notifyIcon{window: d.window, id: 1, flags: 1 | 2 | 4 | 0x80, callback: wmTray}
	x.size = uint32(unsafe.Sizeof(x))
	x.icon = d.icon(n)
	tip := "Baton"
	if n > 0 {
		tip += "\n" + fmt.Sprintf(d.say("%d new", "%d 条新消息"), n)
	}
	u, _ := windows.UTF16FromString(tip)
	copy(x.tip[:127], u)
	_, _, _ = shell32.NewProc("Shell_NotifyIconW").Call(uintptr(what), uintptr(unsafe.Pointer(&x)))
	if what == 0 {
		x.version = 4
		_, _, _ = shell32.NewProc("Shell_NotifyIconW").Call(4, uintptr(unsafe.Pointer(&x)))
	}
}

// icon is the one with this number on it, in the size that this screen wants.
func (d *desk) icon(n int) uintptr {
	n = min(n, 10)
	want := int(user("GetSystemMetricsForDpi", 49, uintptr(max(96, user("GetDpiForSystem")))))
	sizes := []int{16, 20, 24, 32, 40, 48}
	size := sizes[len(sizes)-1]
	if i := slices.IndexFunc(sizes, func(s int) bool { return s >= want }); i >= 0 {
		size = sizes[i]
	}
	if h := d.icons[[2]int{size, n}]; h != 0 {
		return h
	}
	data, _ := assets.Tray.ReadFile(fmt.Sprintf("tray-%d.png", size))
	all, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	one := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(one, one.Rect, all, image.Pt(n*size, 0), draw.Src)
	var b bytes.Buffer
	_ = png.Encode(&b, one)
	h := user("CreateIconFromResourceEx", uintptr(unsafe.Pointer(&b.Bytes()[0])), uintptr(b.Len()), 1, 0x30000, uintptr(size), uintptr(size), 0)
	d.icons[[2]int{size, n}] = h
	return h
}

func (d *desk) ring(r DeskRing) {
	d.onMain(func() {
		if err := d.toast(r); err != nil {
			fmt.Fprintln(os.Stderr, "notification:", err)
		}
	})
}

func (d *desk) keep(yes func(string) bool) {
	d.onMain(func() {
		if err := d.tidy(yes); err != nil {
			fmt.Fprintln(os.Stderr, "notifications:", err)
		}
	})
}

func (d *desk) back() {
	d.onMain(func() {
		if !d.loaded && !d.out && d.noteTitle != "" {
			d.noteTitle = ""
			d.load(first(d.want, "/"))
		}
	})
}

func (d *desk) signedOut(title, how string) {
	d.onMain(func() {
		d.out, d.loaded = true, false
		d.note(title, how)
	})
}

// ---- Always there ------------------------------------------------------------------------

const deskPlace = "Beside the clock"

// The app is the same program in another file: one that Windows starts without a black window.
func appPath() string  { return Home("app", "Baton.exe") }
func iconPath() string { return Home("baton.png") }

func inApp() bool {
	exe, _ := os.Executable()
	return strings.EqualFold(filepath.Clean(exe), filepath.Clean(appPath()))
}

// withoutTerminal is a program that Windows does not open a black window for. What it
// is stands in two bytes: https://learn.microsoft.com/windows/win32/debug/pe-format#windows-subsystem
func withoutTerminal(program []byte) ([]byte, error) {
	if len(program) < 0x40 {
		return nil, errors.New("this is no program")
	}
	at := int(binary.LittleEndian.Uint32(program[0x3c:])) + 4 + 20 + 68
	if at < 0 || at+2 > len(program) || binary.LittleEndian.Uint16(program[at:]) != 3 {
		return nil, errors.New("this is no program with a terminal")
	}
	out := bytes.Clone(program)
	out[at] = 2
	return out, nil
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func startMenu() string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Baton.lnk")
}

// shortcut is what the Start menu lists: https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-ishelllinkw
func shortcut(at, program, icon string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	class, kind := guid("00021401-0000-0000-C000-000000000046"), guid("000214F9-0000-0000-C000-000000000046")
	var link *com
	code, _, _ := combase.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&class)), 0, 1, uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&link)))
	if err := failed(code); err != nil {
		return err
	}
	defer link.release()
	file, err := link.as("0000010B-0000-0000-C000-000000000046")
	if err != nil {
		return err
	}
	defer file.release()
	return errors.Join(os.MkdirAll(filepath.Dir(at), 0o755), link.call(20, uintptr(unsafe.Pointer(wide(program)))), link.call(17, uintptr(unsafe.Pointer(wide(icon))), 0), file.call(6, uintptr(unsafe.Pointer(wide(at))), 1))
}

func stopDesk() {
	for end := time.Now().Add(5 * time.Second); otherDesk() != 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		tellDesk(wmQuit)
	}
}

// startDesk puts Baton beside the clock, from now on.
func startDesk() (bool, error) {
	if trial() {
		return false, nil // it must not take the place of the real one
	}
	from := program()
	if !exists(from) { // not installed: a build that somebody tries
		from, _ = os.Executable()
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return false, err
	}
	if data, err = withoutTerminal(data); err != nil {
		return false, err
	}
	stopDesk()
	if was, _ := os.ReadFile(appPath()); !bytes.Equal(was, data) {
		if err := replaceFile(appPath(), data, 0o755); err != nil {
			return false, err
		}
	}
	_, _ = writePrivate(iconPath(), assets.PNG), writePrivate(Home("baton.ico"), assets.ICO)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	err = k.SetStringValue("Baton", `"`+appPath()+`"`)
	_ = k.Close()
	if err != nil {
		return false, err
	}
	if err := shortcut(startMenu(), appPath(), Home("baton.ico")); err != nil {
		return false, err
	}
	return true, openDesk()
}

// openDesk starts it from the desktop, so that it does not end with the AI tool or the terminal that this runs in.
func openDesk() error {
	_ = exec.Command("explorer.exe", appPath()).Run() // it always says that it failed
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if otherDesk() != 0 {
			return nil
		}
	}
	return exec.Command(appPath()).Start()
}

// showDesk opens the window. It is false when Baton is not there.
func showDesk() bool {
	if trial() {
		return false
	}
	if !tellDesk(wmShow) && (!exists(appPath()) || openDesk() != nil) {
		return false
	}
	tellDesk(wmShow)
	return true
}

func forgetDesk() {
	forgetToasts()
	if trial() {
		return
	}
	stopDesk()
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue("Baton")
		_ = k.Close()
	}
	os.Remove(startMenu())
}

func SayFromApp() error { return errors.New("Only a Mac has an app for this.") }
