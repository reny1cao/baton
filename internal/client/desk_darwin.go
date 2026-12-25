package client

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/reny1cao/baton/assets"
	. "github.com/reny1cao/baton/internal/wire"
)

// Baton in the menu bar. What waits stands there for as long as it waits, and a
// click opens it, ready to be dealt with. The words come from the hub, and so
// does the page, so there is nothing here to keep in step.
//
// All of it is done with what macOS brings, called directly: the program stays
// one file that any computer can build. AppKit wants to be called from the
// first thread of a program only. Everything that touches it goes through onMain.

func init() {
	if inApp() || len(os.Args) > 1 && os.Args[1] == "desk" {
		runtime.LockOSThread()
	}
}

type point struct{ X, Y float64 }
type size struct{ W, H float64 }
type rect struct {
	Origin point
	Size   size
}

const deskWidth, deskMost, deskLeast = 440.0, 660.0, 220.0

func sel(name string) objc.SEL                   { return objc.RegisterName(name) }
func class(name string) objc.ID                  { return objc.ID(objc.GetClass(name)) }
func send(o objc.ID, m string, a ...any) objc.ID { return o.Send(sel(m), a...) }
func made(name string) objc.ID                   { return send(send(class(name), "alloc"), "init") }

func ns(s string) objc.ID {
	return send(class("NSString"), "stringWithUTF8String:", strings.ReplaceAll(s, "\x00", ""))
}
func text8(o objc.ID) string {
	if o == 0 {
		return ""
	}
	return objc.Send[string](o, sel("UTF8String"))
}

// tell calls a block that macOS made. purego's own Invoke knows only those made in Go.
// Where the code of a block stands in it is fixed: https://clang.llvm.org/docs/Block-ABI-Apple.html
func tell(b objc.Block, args ...uintptr) {
	code := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&b)), 16))
	purego.SyscallN(code, append([]uintptr{uintptr(b)}, args...)...)
}
func nsURL(s string) objc.ID { return send(class("NSURL"), "URLWithString:", ns(s)) }

type desk struct {
	b        *Baton
	password string
	version  string
	claude   bool
	zh       bool

	// Only the first thread touches these.
	me, item, button, popover, controller, web, window objc.ID
	loaded, dock, out                                  bool
	height                                             float64
	want                                               string // the page to open once there is a connection

	mu   sync.Mutex
	todo []func()
	now  Desk
}

var theDesk *desk

// onMain runs f on the first thread, soon.
func (d *desk) onMain(f func()) {
	d.mu.Lock()
	d.todo = append(d.todo, f)
	d.mu.Unlock()
	send(d.me, "performSelectorOnMainThread:withObject:waitUntilDone:", sel("batonRun:"), objc.ID(0), false)
}

func (d *desk) say(en, zh string) string {
	if d.zh {
		return zh
	}
	return en
}

// RunDesk is the app in the menu bar. It returns when the person quits it.
func RunDesk(version string) error {
	for _, lib := range []string{"AppKit.framework/AppKit", "WebKit.framework/WebKit", "UserNotifications.framework/UserNotifications"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+lib, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return err
		}
	}
	b, err := Load()
	if err != nil {
		return err
	}
	password, err := LoadPassword(b.Config.Address)
	if err != nil {
		return err
	}
	defer register(version)()
	d := &desk{b: b, password: password, version: version, height: deskMost, claude: exists(userHome("Applications", "Claude Code URL Handler.app"))}
	theDesk = d
	d.zh = strings.HasPrefix(text8(send(send(class("NSLocale"), "preferredLanguages"), "firstObject")), "zh")

	app := send(class("NSApplication"), "sharedApplication")
	send(app, "setActivationPolicy:", 1) // no Dock icon, no menu of its own
	if err := d.build(app); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go d.follow(ctx)
	go d.watchRoom(ctx)
	send(app, "run")
	return nil
}

func (d *desk) build(app objc.ID) error {
	on := func(name string, fn any) objc.MethodDef { return objc.MethodDef{Cmd: sel(name), Fn: fn} }
	kind, err := objc.RegisterClass("BatonDesk", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		on("batonRun:", func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			d.mu.Lock()
			todo := d.todo
			d.todo = nil
			d.mu.Unlock()
			for _, f := range todo {
				f()
			}
		}),
		on("batonClick:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { d.click() }),
		on("batonBrowser:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { go d.b.Open(context.Background(), func(string, ...any) {}) }),
		// Someone opened the app again: from Spotlight, the Dock, or with "baton open".
		on("applicationShouldHandleReopen:hasVisibleWindows:", func(_ objc.ID, _ objc.SEL, _ objc.ID, _ bool) bool {
			d.show("/")
			return false
		}),
		on("webView:decidePolicyForNavigationAction:decisionHandler:", func(_ objc.ID, _ objc.SEL, _, action objc.ID, decide objc.Block) {
			to := text8(send(send(send(action, "request"), "URL"), "absoluteString"))
			tell(decide, map[bool]uintptr{true: 1}[d.stays(to, objc.Send[bool](action, sel("shouldPerformDownload")))])
		}),
		on("webView:didFinishNavigation:", func(_ objc.ID, _ objc.SEL, _, _ objc.ID) { d.loaded = !d.out }),
		on("webView:didFailProvisionalNavigation:withError:", func(_ objc.ID, _ objc.SEL, _, _, err objc.ID) { d.failed(err) }),
		on("webView:didFailNavigation:withError:", func(_ objc.ID, _ objc.SEL, _, _, err objc.ID) { d.failed(err) }),
		on("webViewWebContentProcessDidTerminate:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { d.loaded = false }),
		on("webView:runJavaScriptConfirmPanelWithMessage:initiatedByFrame:completionHandler:", func(_ objc.ID, _ objc.SEL, _, message, _ objc.ID, answer objc.Block) {
			alert := made("NSAlert")
			send(alert, "setMessageText:", message)
			send(alert, "addButtonWithTitle:", ns(d.say("Yes", "确定")))
			send(alert, "addButtonWithTitle:", ns(d.say("Cancel", "取消")))
			tell(answer, map[bool]uintptr{true: 1}[int(send(alert, "runModal")) == 1000])
		}),
		// The page says how tall it is, so that one short thing does not sit in a big empty window.
		on("userContentController:didReceiveScriptMessage:", func(_ objc.ID, _ objc.SEL, _, message objc.ID) {
			if h := objc.Send[float64](send(message, "body"), sel("doubleValue")); h > 0 {
				d.height = min(deskMost, max(deskLeast, h))
				d.resize()
			}
		}),
		on("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", func(_ objc.ID, _ objc.SEL, _, response objc.ID, done objc.Block) {
			id := text8(send(send(send(response, "notification"), "request"), "identifier"))
			d.show(pageOf(id))
			tell(done)
		}),
		on("userNotificationCenter:willPresentNotification:withCompletionHandler:", func(_ objc.ID, _ objc.SEL, _, _ objc.ID, show objc.Block) {
			tell(show, 1<<1|1<<3|1<<4) // sound, list and banner, also while the window is open
		}),
	})
	if err != nil {
		return err
	}
	d.me = send(objc.ID(kind), "new")
	send(app, "setDelegate:", d.me)
	d.editMenu(app)

	// The mark, and beside it the words.
	d.item = send(send(send(class("NSStatusBar"), "systemStatusBar"), "statusItemWithLength:", -1.0), "retain")
	send(d.item, "setAutosaveName:", ns("baton")) // it stays where the person puts it
	d.button = send(d.item, "button")
	data := send(class("NSData"), "dataWithBytes:length:", &assets.MenuBar[0], len(assets.MenuBar))
	icon := send(send(class("NSImage"), "alloc"), "initWithData:", data)
	send(icon, "setSize:", size{18, 18})
	send(icon, "setTemplate:", true)
	send(d.button, "setImage:", icon)
	send(d.button, "setImagePosition:", 2) // before the words
	send(d.button, "setTarget:", d.me)
	send(d.button, "setAction:", sel("batonClick:"))
	send(d.button, "sendActionOn:", 1<<2|1<<4) // either button, when it goes up
	send(d.button, "setAccessibilityLabel:", ns("Baton"))

	// The page. It keeps nothing on disk: the password is in the keychain and nowhere else.
	config := made("WKWebViewConfiguration")
	store := send(class("WKWebsiteDataStore"), "nonPersistentDataStore")
	send(config, "setWebsiteDataStore:", store)
	send(config, "setApplicationNameForUserAgent:", ns("BatonDesk"+map[bool]string{true: "+Claude"}[d.claude]))
	send(send(config, "userContentController"), "addScriptMessageHandler:name:", d.me, ns("baton"))
	d.web = send(send(class("WKWebView"), "alloc"), "initWithFrame:configuration:", rect{Size: size{deskWidth, d.height}}, config)
	send(d.web, "setNavigationDelegate:", d.me)
	send(d.web, "setUIDelegate:", d.me)
	d.controller = made("NSViewController")
	send(d.controller, "setView:", d.web)
	d.popover = made("NSPopover")
	send(d.popover, "setContentViewController:", d.controller)
	send(d.popover, "setContentSize:", size{deskWidth, d.height})
	send(d.popover, "setBehavior:", 1) // a click elsewhere closes it

	// This computer is signed in already, and so is its page.
	secure := map[bool]string{true: "; Secure"}[strings.HasPrefix(d.b.Config.URL, "https://")]
	login := base64.StdEncoding.EncodeToString([]byte(d.b.Config.Address + ":" + d.password))
	cookies := send(store, "httpCookieStore")
	for _, line := range []string{"baton=" + login + "; Path=/; HttpOnly; SameSite=Lax" + secure, "lang=" + d.say("en", "zh") + "; Path=/; SameSite=Lax"} {
		head := send(class("NSDictionary"), "dictionaryWithObject:forKey:", ns(line), ns("Set-Cookie"))
		cookie := send(send(class("NSHTTPCookie"), "cookiesWithResponseHeaderFields:forURL:", head, nsURL(d.b.Config.URL)), "firstObject")
		send(cookies, "setCookie:completionHandler:", cookie, objc.ID(0))
	}
	// Loaded before the first click, so that the click shows it at once.
	d.load("/")

	if center := d.center(); center != 0 {
		send(center, "setDelegate:", d.me)
		send(center, "requestAuthorizationWithOptions:completionHandler:", 1<<0|1<<1|1<<2, objc.NewBlock(func(_ objc.Block, _ bool, _ objc.ID) {}))
	}
	return nil
}

// pageOf is where a notification leads.
func pageOf(id string) string { return "/m/" + strings.TrimPrefix(id, "late:") }

// editMenu is never seen, but without it ⌘C, ⌘V and ⌘Z do nothing in an answer.
func (d *desk) editMenu(app objc.ID) {
	bar, holder, menu := made("NSMenu"), made("NSMenuItem"), made("NSMenu")
	for _, x := range [][2]string{{"undo:", "z"}, {"redo:", "Z"}, {"cut:", "x"}, {"copy:", "c"}, {"paste:", "v"}, {"selectAll:", "a"}, {"performClose:", "w"}} {
		send(menu, "addItemWithTitle:action:keyEquivalent:", ns(x[0]), sel(x[0]), ns(x[1]))
	}
	send(holder, "setSubmenu:", menu)
	send(bar, "addItem:", holder)
	send(app, "setMainMenu:", bar)
}

func (d *desk) load(to string) {
	d.want, d.loaded = to, false
	send(d.web, "loadRequest:", send(class("NSURLRequest"), "requestWithURL:", nsURL(d.b.Config.URL+to)))
}

// failed shows that there is no connection. What waits is not lost, and the page comes back by itself.
func (d *desk) failed(err objc.ID) {
	if int(send(err, "code")) == -999 || text8(send(err, "domain")) == "WebKitErrorDomain" {
		return // another page was asked for, or this one was a download
	}
	d.loaded = false
	d.note(d.say("No connection.", "连不上团队服务器"), d.say("Nothing is lost: what waits for you is on the team server. This comes back by itself.", "等你的事都还在服务器上，没有丢。连上以后，这里会自己回来。"))
}

func (d *desk) note(title, body string) {
	send(d.web, "loadHTMLString:baseURL:", ns(`<!doctype html><meta name="color-scheme" content="light dark"><body style="font:16px/1.5 -apple-system;padding:24px 26px"><h1 style="font-size:21px;margin:0 0 8px">`+title+`</h1><p style="margin:0;opacity:.7">`+body+`</p>`), objc.ID(0))
	d.height = deskLeast
	d.resize()
}

// stays says whether an address belongs in this window. The rest goes where the person has it: the browser, or Claude Code.
func (d *desk) stays(to string, download bool) bool {
	u, err := url.Parse(to)
	home, _ := url.Parse(d.b.Config.URL)
	switch {
	case err != nil:
		return false
	case u.Scheme == "about":
		return true
	case u.Host == home.Host && u.Scheme == home.Scheme:
		if download {
			go d.download(u.EscapedPath())
		}
		return !download
	case slices.Contains([]string{"https", "http", "mailto", "claude-cli"}, u.Scheme):
		send(send(class("NSWorkspace"), "sharedWorkspace"), "openURL:", nsURL(to))
		d.close()
	}
	return false
}

// download puts a file that came with a message in the Downloads folder and shows it there.
func (d *desk) download(at string) {
	err := func() error {
		req, err := http.NewRequest("GET", d.b.Config.URL+at, nil)
		if err != nil {
			return err
		}
		req.AddCookie(&http.Cookie{Name: "baton", Value: base64.StdEncoding.EncodeToString([]byte(d.b.Config.Address + ":" + d.password))})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New(res.Status)
		}
		name := "file"
		if _, x, ok := strings.Cut(res.Header.Get("Content-Disposition"), "filename="); ok {
			name = strings.Trim(x, `"`)
		}
		if _, x, ok := strings.Cut(res.Header.Get("Content-Disposition"), "filename*=utf-8''"); ok {
			if x, err := url.PathUnescape(x); err == nil {
				name = x
			}
		}
		name = strings.TrimLeft(path.Base(name), ".")
		ext := filepath.Ext(name)
		var f *os.File
		for n := 1; ; n++ {
			as := name
			if n > 1 {
				as = fmt.Sprintf("%s %d%s", strings.TrimSuffix(name, ext), n, ext)
			}
			if f, err = os.OpenFile(userHome("Downloads", as), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil || !os.IsExist(err) {
				break
			}
		}
		if err != nil {
			return err
		}
		if _, err = io.Copy(f, res.Body); errors.Join(err, f.Close()) != nil {
			return err
		}
		return quietly("open", os.Environ(), "-R", f.Name())
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, "download:", err)
	}
}

// ---- The window ---------------------------------------------------------------------

func (d *desk) click() {
	app := send(class("NSApplication"), "sharedApplication")
	event := send(app, "currentEvent")
	if event != 0 && (int(send(event, "type")) == 4 || int(send(event, "modifierFlags"))&(1<<18) != 0) { // the other button, or with Control
		menu := made("NSMenu")
		send(send(menu, "addItemWithTitle:action:keyEquivalent:", ns(d.say("Open in the browser", "在浏览器里打开")), sel("batonBrowser:"), ns("")), "setTarget:", d.me)
		send(menu, "addItem:", send(class("NSMenuItem"), "separatorItem"))
		send(send(menu, "addItemWithTitle:action:keyEquivalent:", ns(d.say("Quit Baton", "退出 Baton")), sel("terminate:"), ns("")), "setTarget:", app)
		send(menu, "popUpMenuPositioningItem:atLocation:inView:", objc.ID(0), point{0, objc.Send[rect](d.button, sel("bounds")).Size.H + 6}, d.button)
		return
	}
	if objc.Send[bool](d.popover, sel("isShown")) {
		d.close()
		return
	}
	d.show("/")
}

func (d *desk) close() {
	send(d.popover, "performClose:", objc.ID(0))
	if d.window != 0 {
		send(d.window, "orderOut:", objc.ID(0))
	}
}

func (d *desk) show(to string) {
	if d.loaded {
		send(d.web, "evaluateJavaScript:completionHandler:", ns(fmt.Sprintf("window.batonShow&&batonShow(%q)", to)), objc.ID(0))
	} else if !d.out {
		d.load(to)
	}
	send(send(class("NSApplication"), "sharedApplication"), "activateIgnoringOtherApps:", true)
	if d.seen() {
		if d.window != 0 {
			send(d.window, "orderOut:", objc.ID(0))
			send(d.window, "setContentViewController:", objc.ID(0))
			send(d.popover, "setContentViewController:", d.controller)
			d.window = 0
		}
		d.resize()
		send(d.popover, "showRelativeToRect:ofView:preferredEdge:", objc.Send[rect](d.button, sel("bounds")), d.button, 1)
		send(send(d.web, "window"), "makeKeyWindow")
		return
	}
	// The menu bar has no room for the mark, so there is nothing to hang the window on.
	if d.window == 0 {
		send(d.popover, "setContentViewController:", made("NSViewController"))
		d.window = send(send(class("NSWindow"), "windowWithContentViewController:", d.controller), "retain")
		send(d.window, "setStyleMask:", 1|2) // a title and a way to close it
		send(d.window, "setTitle:", ns("Baton"))
		send(d.window, "setReleasedWhenClosed:", false)
		d.resize()
		send(d.window, "center")
	}
	send(d.window, "makeKeyAndOrderFront:", objc.ID(0))
}

func (d *desk) resize() {
	if d.window != 0 {
		send(d.window, "setContentSize:", size{deskWidth, d.height})
		return
	}
	send(d.popover, "setContentSize:", size{deskWidth, d.height})
}

// ---- What stands in the menu bar ----------------------------------------------------------

// seen is whether the mark can be seen. On a computer with a notch, macOS
// leaves out what does not fit, without a word.
func (d *desk) seen() bool {
	return int(send(send(d.button, "window"), "occlusionState"))&2 != 0
}

// watchRoom moves to the Dock, with the number on the icon, while something waits
// and the menu bar has no room to say so.
func (d *desk) watchRoom(ctx context.Context) {
	hidden := 0
	for tick := time.NewTicker(5 * time.Second); ; {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		d.onMain(func() {
			app := send(class("NSApplication"), "sharedApplication")
			// A film or a game in full screen hides the whole menu bar. That is no lack of room.
			if away := int(send(app, "currentSystemPresentationOptions"))&(1<<2|1<<3|1<<10) != 0; d.seen() || away {
				hidden = 0
			} else {
				hidden++
			}
			d.mu.Lock()
			count := d.now.Count
			d.mu.Unlock()
			if dock := hidden >= 3 && count > 0; dock != d.dock {
				d.dock = dock
				send(app, "setActivationPolicy:", map[bool]int{false: 1}[dock])
			}
			if d.dock {
				send(send(app, "dockTile"), "setBadgeLabel:", ns(fmt.Sprint(count)))
			}
		})
	}
}

// title is short: a menu bar has little room, and less with a notch.
func (x *Desk) title() string {
	if x.Count == 0 {
		return ""
	}
	s := Cut(x.Title, 26)
	if x.Count > 1 {
		s += fmt.Sprintf(" +%d", x.Count-1)
	}
	if x.Age != "" {
		s += " · " + x.Age
	}
	return " " + s
}

func (d *desk) follow(ctx context.Context) {
	mark, wait := "", 2*time.Second
	for ctx.Err() == nil {
		// It tells the person from here on, and the AI tools stay silent, see lead.
		if data, _ := os.ReadFile(lockPath()); string(data) != fmt.Sprint(os.Getpid()) {
			_ = writePrivate(lockPath(), []byte(fmt.Sprint(os.Getpid())))
		}
		_ = os.Chtimes(lockPath(), time.Now(), time.Now())
		var now Desk
		soon, cancel := context.WithTimeout(ctx, 45*time.Second)
		err := d.b.Hub.Call(soon, "GET", "/api/now?lang="+d.say("en", "zh")+"&seen="+url.QueryEscape(mark), nil, &now)
		cancel()
		var hub *HubError
		if errors.As(err, &hub) && (hub.Status == 401 || hub.Status == 403) {
			d.onMain(func() {
				d.out = true
				send(d.button, "setTitle:", ns(d.say(" signed out", " 已退出登录")))
				d.note(d.say("This computer is signed out.", "这台电脑已退出登录"), d.say("Your messages are safe. To come back in, open a new link for this computer: on a device that is still signed in, choose Team, then “Add a computer”.", "你的消息都还在。想重新登录：在还登录着的设备上打开“团队”，点“添加电脑”，再在这里打开那个链接。"))
			})
			return // trying a dead password again could lock out everyone at this address
		}
		if err != nil {
			// What it said before may be wrong by now, so it is grey until it is known again.
			d.onMain(func() { send(d.button, "setAppearsDisabled:", true) })
			mark = ""
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			continue
		}
		wait = 2 * time.Second
		mark = now.Mark
		d.mu.Lock()
		d.now = now
		d.mu.Unlock()
		d.onMain(func() { d.stand(now) })
		d.ring(now)
	}
}

func (d *desk) stand(now Desk) {
	send(d.button, "setAppearsDisabled:", false)
	send(d.button, "setTitle:", ns(now.title()))
	tip := "Baton"
	if now.Count > 0 {
		tip = now.Title + ": " + now.About
	}
	send(d.button, "setToolTip:", ns(tip))
	send(d.button, "setAccessibilityLabel:", ns(Join(". ", "Baton", now.Title, now.About, now.Age)))
	if !d.loaded && !d.out {
		d.load(first(d.want, "/"))
	}
}

// ---- Notifications -------------------------------------------------------------------------

// center is where notifications go. Only a program inside an app has one.
func (d *desk) center() objc.ID {
	if text8(send(send(class("NSBundle"), "mainBundle"), "bundleIdentifier")) == "" {
		return 0
	}
	return send(class("UNUserNotificationCenter"), "currentNotificationCenter")
}

func (d *desk) ring(now Desk) {
	center := d.center()
	if center == 0 {
		return
	}
	c, err := LoadConfig()
	keys := unshown(each(now.Rings, func(r DeskRing) string { return r.Key })...)
	fresh := slices.DeleteFunc(slices.Clone(now.Rings), func(r DeskRing) bool { return !slices.Contains(keys, r.Key) })
	d.onMain(func() {
		if err == nil && !c.Quiet() && len(fresh) > 0 {
			id, title, body := fresh[0].ID, fresh[0].Title, fresh[0].Body
			if strings.HasPrefix(fresh[0].Key, "late:") {
				id = "late:" + id
			}
			if len(fresh) > 1 { // after a holiday it must not be fifty
				id, title, body = "many", now.Many, strings.Join(each(fresh[:min(3, len(fresh))], func(r DeskRing) string { return r.Title }), "\n")
			}
			content := made("UNMutableNotificationContent")
			send(content, "setTitle:", ns(title))
			send(content, "setBody:", ns(Cut(body, 300)))
			send(content, "setSound:", send(class("UNNotificationSound"), "defaultSound"))
			request := send(class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", ns(id), content, objc.ID(0))
			send(center, "addNotificationRequest:withCompletionHandler:", request, objc.ID(0))
			// Heard or not, from here on it stands in the menu bar.
			markShown(keys)
		}
		// What was dealt with, here or on the phone, leaves the notification center too.
		send(center, "getDeliveredNotificationsWithCompletionHandler:", objc.NewBlock(func(_ objc.Block, list objc.ID) {
			var old []objc.ID
			for i := range int(send(list, "count")) {
				id := send(send(send(list, "objectAtIndex:", i), "request"), "identifier")
				if s := text8(id); !slices.Contains(now.Waits, s) && !strings.HasPrefix(s, "late:") && (s != "many" || now.Count == 0) {
					old = append(old, id)
				}
			}
			for _, id := range old {
				send(center, "removeDeliveredNotificationsWithIdentifiers:", send(class("NSArray"), "arrayWithObject:", id))
			}
		}))
	})
}

// SayFromApp shows one notification and ends: for when Baton is not in the menu
// bar. A click on it starts the app.
func SayFromApp() error {
	for _, lib := range []string{"Foundation.framework/Foundation", "UserNotifications.framework/UserNotifications"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+lib, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return err
		}
	}
	center := (*desk)(nil).center()
	if center == 0 {
		return errors.New("this program is not in an app")
	}
	done := make(chan error, 1)
	allowed := objc.NewBlock(func(_ objc.Block, yes bool, why objc.ID) {
		if !yes {
			done <- fmt.Errorf("not allowed: %s", text8(send(why, "localizedDescription")))
			return
		}
		content := made("UNMutableNotificationContent")
		send(content, "setTitle:", ns(os.Getenv("BATON_TITLE")))
		send(content, "setBody:", ns(os.Getenv("BATON_BODY")))
		request := send(class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", ns("many"), content, objc.ID(0))
		send(center, "addNotificationRequest:withCompletionHandler:", request, objc.NewBlock(func(_ objc.Block, why objc.ID) {
			if why != 0 {
				done <- errors.New(text8(send(why, "localizedDescription")))
				return
			}
			done <- nil
		}))
	})
	send(center, "requestAuthorizationWithOptions:completionHandler:", 1<<0|1<<1|1<<2, allowed)
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		return errors.New("nobody said whether Baton may")
	}
}
