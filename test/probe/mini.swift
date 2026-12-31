import AppKit
import WebKit
// The smallest app with a page in it, to tell what is Baton's doing and what is the system's.
func say(_ s: String) { print(s); fflush(stdout) }
let app = NSApplication.shared; app.setActivationPolicy(.accessory)
func wait(_ s: Double) { let end = Date().addingTimeInterval(s); while Date() < end { if let e = app.nextEvent(matching: .any, until: Date().addingTimeInterval(0.02), inMode: .default, dequeue: true) { app.sendEvent(e) } } }
func shot(_ n: String) { let p = Process(); p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture"); p.arguments = ["-x", "/tmp/probe/" + n + ".png"]; try! p.run(); p.waitUntilExit() }
let html = "<meta charset=utf-8><style>:root{color-scheme:light dark}textarea{font:16px system-ui;border:0;outline:0;width:300px;background:none;color:#1b1918;field-sizing:content;resize:none}</style><p>Page</p><textarea autofocus></textarea><script>document.querySelector('textarea').focus()</script>"
func state(_ w: WKWebView, _ n: String) {
  var got = false
  w.evaluateJavaScript("[document.hasFocus(),document.visibilityState,document.activeElement.tagName,document.querySelector('textarea').value,innerWidth].join()") { r, e in say("\(n): page says \(r ?? e ?? "nothing"); active \(app.isActive) key \(w.window?.isKeyWindow ?? false) visible \(w.window?.occlusionState.contains(.visible) ?? false) first \(w.window?.firstResponder === w)"); got = true }
  for _ in 0..<30 where !got { wait(0.1) }
  if !got { say(n + ": no answer") }
}
func web(_ clear: Bool) -> WKWebView { let w = WKWebView(frame: NSRect(x: 0, y: 0, width: 400, height: 300), configuration: WKWebViewConfiguration()); if clear { w.setValue(false, forKey: "drawsBackground") }; w.loadHTMLString(html, baseURL: nil); return w }
app.finishLaunching()
let item = NSStatusBar.system.statusItem(withLength: 40); item.button!.title = "M"; wait(2)
for clear in [false, true] {
  let w = web(clear); wait(2); let c = NSViewController(); c.view = w
  let win = NSWindow(contentViewController: c); win.styleMask = [.titled]; win.setContentSize(NSSize(width: 400, height: 300)); win.center()
  app.activate(ignoringOtherApps: true); win.makeKeyAndOrderFront(nil); win.makeFirstResponder(w); wait(2)
  state(w, "window clear \(clear)"); for i in 0..<4 { shot("mini-window-\(clear)-\(i)"); wait(0.2) }; win.orderOut(nil)
  let w2 = web(clear); wait(2); let c2 = NSViewController(); c2.view = w2; let p = NSPopover(); p.contentViewController = c2; p.contentSize = NSSize(width: 400, height: 300)
  app.activate(ignoringOtherApps: true); p.show(relativeTo: item.button!.bounds, of: item.button!, preferredEdge: .minY); w2.window?.makeKey(); w2.window?.makeFirstResponder(w2); wait(2)
  state(w2, "popover clear \(clear)"); for i in 0..<4 { shot("mini-popover-\(clear)-\(i)"); wait(0.2) }; p.close(); wait(1)
}
NSWorkspace.shared.open([URL(string: "http://localhost:7999/")!], withApplicationAt: URL(fileURLWithPath: "/Applications/Safari.app"), configuration: NSWorkspace.OpenConfiguration()); wait(8); shot("safari")
