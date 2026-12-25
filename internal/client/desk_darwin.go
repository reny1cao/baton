package client

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/reny1cao/baton/assets"
	. "github.com/reny1cao/baton/internal/wire"
)

// Baton in the menu bar: how many messages there are, and under it the
// conversations. The words come from the hub, and so does the page, so there is
// nothing here to keep in step.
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
	*deskApp
	open atomic.Bool // the window

	// Only the first thread touches these.
	me, item, button, popover, controller, web, window objc.ID
	loaded, dock, out                                  bool
	want                                               string  // the page to open once there is a connection
	kinds                                              objc.ID // of notifications, by the buttons they have

	todoMu sync.Mutex
	todo   []func()
}

// onMain runs f on the first thread, soon.
func (d *desk) onMain(f func()) {
	d.todoMu.Lock()
	d.todo = append(d.todo, f)
	d.todoMu.Unlock()
	send(d.me, "performSelectorOnMainThread:withObject:waitUntilDone:", sel("batonRun:"), objc.ID(0), false)
}

// RunDesk is the app in the menu bar. It returns when the person quits it.
func RunDesk(version string) error {
	for _, lib := range []string{"AppKit.framework/AppKit", "WebKit.framework/WebKit", "UserNotifications.framework/UserNotifications", "CoreGraphics.framework/CoreGraphics"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+lib, purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return err
		}
	}
	purego.RegisterLibFunc(&sinceInput, purego.RTLD_DEFAULT, "CGEventSourceSecondsSinceLastEventType")
	shared, err := newDesk(strings.HasPrefix(text8(send(send(class("NSLocale"), "preferredLanguages"), "firstObject")), "zh"))
	if err != nil {
		return err
	}
	defer register(version)()
	d := &desk{deskApp: shared}
	d.on = d

	app := send(class("NSApplication"), "sharedApplication")
	send(app, "setActivationPolicy:", 1) // no Dock icon, no menu of its own
	if err := d.build(app); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go d.follow(ctx)
	go d.watchRoom(ctx)
	if first := Home("desk-seen"); !exists(first) {
		// Nobody looks for a new mark in the menu bar, so the first time it shows itself.
		_ = writePrivate(first, nil)
		time.AfterFunc(1500*time.Millisecond, func() { d.onMain(func() { d.show("") }) })
	}
	send(app, "run")
	return nil
}

func (d *desk) build(app objc.ID) error {
	on := func(name string, fn any) objc.MethodDef { return objc.MethodDef{Cmd: sel(name), Fn: fn} }
	kind, err := objc.RegisterClass("BatonDesk", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		on("batonRun:", func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			d.todoMu.Lock()
			todo := d.todo
			d.todo = nil
			d.todoMu.Unlock()
			for _, f := range todo {
				f()
			}
		}),
		on("batonClick:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { d.click() }),
		on("batonBrowser:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { go d.b.Open(context.Background(), func(string, ...any) {}) }),
		// Someone opened the app again: from Spotlight, the Dock, or with "baton open".
		on("applicationShouldHandleReopen:hasVisibleWindows:", func(_ objc.ID, _ objc.SEL, _ objc.ID, _ bool) bool {
			d.show("")
			return false
		}),
		on("webView:decidePolicyForNavigationAction:decisionHandler:", func(_ objc.ID, _ objc.SEL, _, action objc.ID, decide objc.Block) {
			to := text8(send(send(send(action, "request"), "URL"), "absoluteString"))
			tell(decide, map[bool]uintptr{true: 1}[d.stays(to, objc.Send[bool](action, sel("shouldPerformDownload")), send(action, "targetFrame") == 0)])
		}),
		on("webView:didFinishNavigation:", func(_ objc.ID, _ objc.SEL, web, _ objc.ID) {
			_, d.loaded = d.outside(text8(send(send(web, "URL"), "absoluteString")))
		}),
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
		on("webView:runOpenPanelWithParameters:initiatedByFrame:completionHandler:", func(_ objc.ID, _ objc.SEL, _, how, _ objc.ID, chosen objc.Block) {
			panel := send(class("NSOpenPanel"), "openPanel")
			send(panel, "setAllowsMultipleSelection:", objc.Send[bool](how, sel("allowsMultipleSelection")))
			send(d.popover, "setBehavior:", 0) // or a click in the panel would close the window
			files := objc.ID(0)
			if int(send(panel, "runModal")) == 1 {
				files = send(panel, "URLs")
			}
			send(d.popover, "setBehavior:", 1)
			tell(chosen, uintptr(files))
			d.focus()
		}),
		on("popoverDidClose:", func(_ objc.ID, _ objc.SEL, _ objc.ID) { d.open.Store(false) }),
		// What the page has to say, see site.js.
		on("userContentController:didReceiveScriptMessage:", func(_ objc.ID, _ objc.SEL, _, message objc.ID) {
			what := send(message, "body")
			switch text8(send(what, "firstObject")) {
			case "hide":
				d.close()
			case "count":
				d.stand(int(send(send(what, "lastObject"), "intValue")))
			}
		}),
		on("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", func(_ objc.ID, _ objc.SEL, _, response objc.ID, done objc.Block) {
			request := send(send(response, "notification"), "request")
			r := DeskRing{ID: text8(send(request, "identifier")), Talk: text8(send(send(request, "content"), "threadIdentifier"))}
			switch action := text8(send(response, "actionIdentifier")); {
			case action == "reply":
				go d.answer(r, text8(send(response, "userText")), false)
			case strings.HasPrefix(action, "pick:"):
				go d.answer(r, strings.TrimPrefix(action, "pick:"), true)
			default:
				d.show(talkPath(r.Talk))
			}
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

	// The mark, and beside it the number.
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

	// The page. What was written and not sent stays on this computer, as in a browser. The
	// password does not: its cookie has no end date, and such a one is never written down.
	config := made("WKWebViewConfiguration")
	store := send(class("WKWebsiteDataStore"), "defaultDataStore")
	send(config, "setWebsiteDataStore:", store)
	send(config, "setApplicationNameForUserAgent:", ns("BatonDesk"))
	send(send(config, "userContentController"), "addScriptMessageHandler:name:", d.me, ns("baton"))
	d.web = send(send(class("WKWebView"), "alloc"), "initWithFrame:configuration:", rect{Size: size{deskWidth, deskHeight}}, config)
	send(d.web, "setNavigationDelegate:", d.me)
	send(d.web, "setUIDelegate:", d.me)
	send(d.web, "setValue:forKey:", send(class("NSNumber"), "numberWithBool:", false), ns("drawsBackground")) // no white flash at night
	d.controller = made("NSViewController")
	send(d.controller, "setView:", d.web)
	d.popover = made("NSPopover")
	send(d.popover, "setContentViewController:", d.controller)
	send(d.popover, "setDelegate:", d.me)
	send(d.popover, "setContentSize:", size{deskWidth, deskHeight})
	send(d.popover, "setBehavior:", 1) // a click elsewhere closes it

	// This computer is signed in already, and so is its page.
	secure := map[bool]string{true: "; Secure"}[strings.HasPrefix(d.b.Config.URL, "https://")]
	cookies := send(store, "httpCookieStore")
	// Loaded before the first click, so that the click shows it at once.
	set := []objc.Block{0, objc.NewBlock(func(objc.Block) { d.onMain(func() { d.load("/") }) })}
	for i, line := range []string{"lang=" + d.say("en", "zh") + "; Path=/; SameSite=Lax", "baton=" + d.login() + "; Path=/; HttpOnly; SameSite=Lax" + secure} {
		head := send(class("NSDictionary"), "dictionaryWithObject:forKey:", ns(line), ns("Set-Cookie"))
		cookie := send(send(class("NSHTTPCookie"), "cookiesWithResponseHeaderFields:forURL:", head, nsURL(d.b.Config.URL)), "firstObject")
		send(cookies, "setCookie:completionHandler:", cookie, set[i])
	}

	if center := d.center(); center != 0 {
		send(center, "setDelegate:", d.me)
		send(center, "requestAuthorizationWithOptions:completionHandler:", 1<<0|1<<1|1<<2, objc.NewBlock(func(_ objc.Block, _ bool, _ objc.ID) {}))
	}
	return nil
}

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
	d.note(d.say("No connection", "没有网络"), d.say("Nothing is lost. This comes back by itself.", "什么都没有丢。有了网络，这里会自己恢复。"))
}

func (d *desk) note(title, body string) {
	send(d.web, "loadHTMLString:baseURL:", ns(notePage(title, body)), objc.ID(0))
}

// stays says whether an address belongs in this window. A link that wants another one is for the browser.
func (d *desk) stays(to string, download, another bool) bool {
	outside, home := d.outside(to)
	switch {
	case outside, home && another && !download:
		send(send(class("NSWorkspace"), "sharedWorkspace"), "openURL:", nsURL(to))
		d.close()
	case home && download:
		if u, err := url.Parse(to); err == nil {
			go d.download(u.RequestURI())
		}
	default:
		return home || strings.HasPrefix(to, "about:")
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
		req.AddCookie(&http.Cookie{Name: "baton", Value: d.login()})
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
	d.show("") // where the person left it
}

func (d *desk) close() {
	send(d.popover, "performClose:", objc.ID(0))
	if d.window != 0 {
		send(d.window, "orderOut:", objc.ID(0))
		d.open.Store(false)
	}
}

func (d *desk) focus() {
	w := send(d.web, "window")
	send(w, "makeKeyWindow")
	send(w, "makeFirstResponder:", d.web)
}

// show opens the window, at an address or as it is.
func (d *desk) show(to string) {
	switch {
	case !d.loaded && !d.out:
		d.load(first(to, d.want, "/"))
	case d.loaded && to != "":
		send(d.web, "evaluateJavaScript:completionHandler:", ns(fmt.Sprintf("window.baton?baton.open(%[1]q):location.href=%[1]q", to)), objc.ID(0))
	}
	d.open.Store(true)
	send(send(class("NSApplication"), "sharedApplication"), "activateIgnoringOtherApps:", true)
	defer d.focus()
	if d.seen() {
		if d.window != 0 {
			send(d.window, "orderOut:", objc.ID(0))
			send(d.window, "setContentViewController:", objc.ID(0))
			send(d.popover, "setContentViewController:", d.controller)
			d.window = 0
		}
		send(d.popover, "setContentSize:", size{deskWidth, deskHeight})
		send(d.popover, "showRelativeToRect:ofView:preferredEdge:", objc.Send[rect](d.button, sel("bounds")), d.button, 1)
		return
	}
	// The menu bar has no room for the mark, so there is nothing to hang the window on.
	if d.window == 0 {
		send(d.popover, "setContentViewController:", made("NSViewController"))
		d.window = send(send(class("NSWindow"), "windowWithContentViewController:", d.controller), "retain")
		send(d.window, "setStyleMask:", 1|2|8) // a title, a way to close it, and to make it larger
		send(d.window, "setTitle:", ns("Baton"))
		send(d.window, "setReleasedWhenClosed:", false)
		send(d.window, "setContentSize:", size{deskWidth, deskHeight})
		send(d.window, "center")
	}
	send(d.window, "makeKeyAndOrderFront:", objc.ID(0))
}

func (d *desk) looking() bool { return d.open.Load() }

var sinceInput func(state int32, kind uint32) float64

func (d *desk) idle() time.Duration {
	return time.Duration(sinceInput(1, ^uint32(0)) * float64(time.Second)) // what the keyboard and the mouse did, any of it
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

func (d *desk) count(n int) { d.onMain(func() { d.stand(n) }) }

func (d *desk) stand(n int) {
	title := ""
	if n > 0 {
		title = fmt.Sprintf(" %d", n)
	}
	if n >= 0 {
		send(d.button, "setTitle:", ns(title))
		send(d.button, "setAccessibilityLabel:", ns("Baton"+title))
	}
	send(d.button, "setAppearsDisabled:", n < 0) // what it said before may be wrong by now
}

func (d *desk) back() {
	d.onMain(func() {
		if !d.loaded && !objc.Send[bool](d.web, sel("isLoading")) {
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

// ---- Notifications -------------------------------------------------------------------------

// center is where notifications go. Only a program inside an app has one.
func (d *desk) center() objc.ID {
	if text8(send(send(class("NSBundle"), "mainBundle"), "bundleIdentifier")) == "" {
		return 0
	}
	return send(class("UNUserNotificationCenter"), "currentNotificationCenter")
}

// kind is a notification with a place to answer, after the options that there are to pick.
func (d *desk) kind(center objc.ID, options []string) objc.ID {
	name := "talk"
	actions := made("NSMutableArray")
	for _, x := range options {
		name += "\x1f" + x
		send(actions, "addObject:", send(class("UNNotificationAction"), "actionWithIdentifier:title:options:", ns("pick:"+x), ns(x), 0))
	}
	send(actions, "addObject:", send(class("UNTextInputNotificationAction"), "actionWithIdentifier:title:options:textInputButtonTitle:textInputPlaceholder:", ns("reply"), ns(d.say("Reply", "回复")), 0, ns(d.say("Send", "发送")), ns(d.say("Message", "发消息"))))
	none := send(class("NSArray"), "array")
	if d.kinds == 0 {
		d.kinds = made("NSMutableSet")
	}
	send(d.kinds, "addObject:", send(class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:", ns(name), actions, none, 0))
	send(center, "setNotificationCategories:", d.kinds)
	return ns(name)
}

func (d *desk) ring(r DeskRing) {
	center := d.center()
	if center == 0 {
		return
	}
	d.onMain(func() {
		content := made("UNMutableNotificationContent")
		send(content, "setTitle:", ns(r.Title))
		send(content, "setBody:", ns(Cut(r.Body, 300)))
		send(content, "setThreadIdentifier:", ns(r.Talk)) // those of one conversation lie on each other
		send(content, "setSound:", send(class("UNNotificationSound"), "defaultSound"))
		if r.Talk != "" && !strings.HasPrefix(r.ID, "not-") {
			send(content, "setCategoryIdentifier:", d.kind(center, r.Options))
		}
		request := send(class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", ns(r.ID), content, objc.ID(0))
		send(center, "addNotificationRequest:withCompletionHandler:", request, objc.ID(0))
	})
}

// keep: what was seen, here or on the phone, leaves the notification center too.
func (d *desk) keep(yes func(string) bool) {
	center := d.center()
	if center == 0 {
		return
	}
	d.onMain(func() {
		send(center, "getDeliveredNotificationsWithCompletionHandler:", objc.NewBlock(func(_ objc.Block, list objc.ID) {
			old := made("NSMutableArray")
			for i := range int(send(list, "count")) {
				if id := send(send(send(list, "objectAtIndex:", i), "request"), "identifier"); !yes(text8(id)) {
					send(old, "addObject:", id)
				}
			}
			send(center, "removeDeliveredNotificationsWithIdentifiers:", old)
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
