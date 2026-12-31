import AppKit
import Carbon
import WebKit
// Finds out what a person sees of the cursor and of the input method in Baton's window.
let out = "/tmp/probe/"
func wait(_ s: Double) { RunLoop.current.run(until: Date().addingTimeInterval(s)) }
func windows(_ all: Bool = false) -> [(String, Int, CGRect)] {
  (CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as! [[String: Any]]).map {
    ($0[kCGWindowOwnerName as String] as? String ?? "?", $0[kCGWindowLayer as String] as! Int, CGRect(dictionaryRepresentation: $0[kCGWindowBounds as String] as! CFDictionary)!)
  }
}
func say(_ s: String) { print(s); fflush(stdout) }
func list(_ t: String) { say("-- windows, front first: \(t); front app \(NSWorkspace.shared.frontmostApplication?.localizedName ?? "none")"); for w in windows() where !["Dock", "Window Server", "Finder"].contains(w.0) { say("   \(w.0) level \(w.1) \(w.2)") } }
func click(_ p: CGPoint) {
  for t in [CGEventType.mouseMoved, .leftMouseDown, .leftMouseUp] { CGEvent(mouseEventSource: nil, mouseType: t, mouseCursorPosition: p, mouseButton: .left)!.post(tap: .cghidEventTap); wait(0.08) }
}
func key(_ c: CGKeyCode) { for d in [true, false] { CGEvent(keyboardEventSource: nil, virtualKey: c, keyDown: d)!.post(tap: .cghidEventTap); wait(0.05) } }
func shot(_ n: String, _ r: CGRect? = nil) {
  let p = Process(); p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
  p.arguments = ["-x"] + (r.map { ["-R\(Int($0.minX)),\(Int($0.minY)),\(Int($0.width)),\(Int($0.height))"] } ?? []) + [out + n + ".png"]
  try! p.run(); p.waitUntilExit()
}
func panel() -> CGRect? { windows().first { $0.0 == "Baton" && $0.2.height > 300 }?.2 }
func mark() -> CGPoint? { windows().filter { $0.1 == 25 && $0.2.minY == 0 && $0.2.height < 60 }.map { CGPoint(x: $0.2.midX, y: $0.2.midY) }.min { $0.x < $1.x } }
var n = 0
func look(_ t: String) {
  n += 1; let k = String(format: "%02d-", n) + t
  say("== \(k)"); list(t)
  guard let w = panel() else { say("   no panel"); shot(k); return }
  let r = CGRect(x: w.minX, y: w.maxY - 75, width: w.width, height: 110)
  for i in 0..<9 { shot("\(k)-s\(i)", r); wait(0.07) }
  shot(k)
}
func input(_ id: String) {
  for s in TISCreateInputSourceList([kTISPropertyInputSourceID as String: id] as CFDictionary, true).takeRetainedValue() as! [TISInputSource] { say("\(id): enable \(TISEnableInputSource(s)) select \(TISSelectInputSource(s))") }
  wait(1)
}
func field() { if let w = panel() { click(CGPoint(x: w.minX + 200, y: w.maxY - 35)); wait(0.6) } }
func toggle() { if let m = mark() { click(m); wait(1.5) } }
list("start")
let group = CommandLine.arguments[1]
let pinyin = [3, 0, 3, 2] as [CGKeyCode]
func type(_ t: [CGKeyCode]) { for c in t { key(c) }; wait(1) }
func run(_ a: [String]) { let p = Process(); p.executableURL = URL(fileURLWithPath: a[0]); p.arguments = Array(a.dropFirst()); try! p.run(); p.waitUntilExit() }
func edit() { if let t = windows().first(where: { $0.1 == 0 && $0.2.width > 300 && $0.2.height > 300 && !["Wallpaper", "Finder", "WindowManager"].contains($0.0) }) { click(CGPoint(x: t.2.midX - 150, y: t.2.midY)); wait(0.6) } }
func textEdit() { NSWorkspace.shared.open(URL(fileURLWithPath: "/System/Applications/TextEdit.app")); wait(4); edit() }
func row() { if let w = panel() { click(CGPoint(x: w.minX + 200, y: w.minY + 150)); wait(1.5) } }
func words(_ t: String) { type(pinyin); look(t); key(49); wait(0.5) }
input("com.apple.inputmethod.SCIM"); input("com.apple.inputmethod.SCIM.ITABC")
func film(_ name: String, _ r: CGRect, _ seconds: Int) -> Process {
  let p = Process(); p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
  p.arguments = ["-v", "-C", "-k", "-x", "-V\(seconds)", "-R\(Int(r.minX)),\(Int(r.minY)),\(Int(r.width)),\(Int(r.height))", out + name + ".mov"]
  try! p.run(); return p
}
func glide(_ to: CGPoint) { let a = CGEvent(source: nil)!.location; for i in 1...25 { let f = Double(i) / 25; CGEvent(mouseEventSource: nil, mouseType: .mouseMoved, mouseCursorPosition: CGPoint(x: a.x + (to.x - a.x) * f, y: a.y + (to.y - a.y) * f), mouseButton: .left)!.post(tap: .cghidEventTap); wait(0.02) } }
func slow(_ t: [CGKeyCode]) { for c in t { key(c); wait(0.25) } }
switch group {
case "before", "after":
  if panel() == nil { toggle() }
  guard let w = panel() else { say("no panel"); break }
  let p = film("film", CGRect(x: 500, y: 0, width: 524, height: 700), 28); wait(3)
  let r = CGPoint(x: w.minX + 200, y: w.minY + 150), f = CGPoint(x: w.minX + 200, y: w.maxY - 35)
  glide(r); wait(0.4); click(r); wait(1.5); glide(f); wait(0.3); click(f); wait(2.5)
  slow(pinyin); wait(3); key(49); wait(2.5); slow(pinyin); wait(2.5); key(49); wait(2); key(36); wait(2.5)
  for _ in 0..<150 where p.isRunning { wait(0.1) }
  if p.isRunning { p.interrupt(); wait(2) }
  say("film: \((try? FileManager.default.attributesOfItem(atPath: out + "film.mov")[.size]) ?? "none")"); shot("last")
case "restart": // opened for the first time long after it started
  if panel() != nil { toggle() }
  run(["/bin/launchctl", "kickstart", "-k", "gui/\(getuid())/io.github.reny1cao.baton"]); wait(8)
  textEdit(); say("shown by itself: \(panel() != nil)"); toggle(); row(); look("row"); field(); look("field"); words("pinyin")
case "send":
  if panel() == nil { toggle() }; row(); words("pinyin"); key(36); wait(1.5); look("sent"); words("pinyin-after"); field(); look("field")
case "file":
  if panel() == nil { toggle() }; row()
  if let w = panel() { click(CGPoint(x: w.minX + 36, y: w.maxY - 35)); wait(3) }; look("panel")
  run(["/usr/bin/osascript", "-e", "tell application \"System Events\" to keystroke \"g\" using {command down, shift down}", "-e", "delay 1", "-e", "tell application \"System Events\" to keystroke \"/tmp/a.png\"", "-e", "delay 1", "-e", "tell application \"System Events\" to key code 36", "-e", "delay 1.5", "-e", "tell application \"System Events\" to key code 36"]); wait(2.5)
  look("chosen"); field(); look("chosen-field"); words("pinyin"); key(36); wait(2); look("sent"); field(); words("pinyin-after")
case "switch": // another app comes to the front while the window is open
  if panel() == nil { toggle() }; row(); look("row")
  NSWorkspace.shared.open(URL(fileURLWithPath: "/System/Applications/TextEdit.app")); wait(4); look("other-app")
  field(); look("field"); words("pinyin")
case "open": // asked for from a terminal, or by a notification
  if panel() != nil { toggle() }; textEdit(); run(["/tmp/baton", "open"]); wait(2); look("opened"); row(); look("row"); field(); look("field"); words("pinyin")
case "killed": // the part of WebKit that draws the page is started anew
  if panel() == nil { toggle() }; row(); field(); toggle(); run(["/usr/bin/pkill", "-9", "-f", "com.apple.WebKit.WebContent"]); wait(2)
  toggle(); wait(2); look("closed-killed"); row(); look("row"); field(); words("pinyin")
  run(["/usr/bin/pkill", "-9", "-f", "com.apple.WebKit.WebContent"]); wait(1); toggle(); toggle(); wait(2); row(); look("open-killed"); field(); words("pinyin-again")
case "dark": // a dark menu bar over a light system, then a colour of one's own
  run(["/usr/bin/defaults", "write", "-g", "AppleAccentColor", "-int", "4"]); run(["/usr/bin/defaults", "write", "com.apple.universalaccess", "reduceTransparency", "-bool", "false"])
  run(["/usr/bin/osascript", "-e", "tell application \"System Events\" to set picture of every desktop to \"/System/Library/Desktop Pictures/Solid Colors/Black.png\""]); wait(2)
  run(["/bin/launchctl", "kickstart", "-k", "gui/\(getuid())/io.github.reny1cao.baton"]); wait(8)
  toggle(); row(); look("row"); words("pinyin")
case "full": // over an app in full screen
  if panel() != nil { toggle() }; textEdit()
  run(["/usr/bin/osascript", "-e", "tell application \"System Events\" to keystroke \"f\" using {command down, control down}"]); wait(3)
  run(["/tmp/baton", "open"]); wait(3); look("opened"); row(); look("row"); field(); words("pinyin")
default: break
}
list("end")
