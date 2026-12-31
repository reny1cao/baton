import AppKit
import Carbon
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
func mark() -> CGPoint? { windows().first { $0.0 == "Baton" && $0.2.height < 60 }.map { CGPoint(x: $0.2.midX, y: $0.2.midY) } }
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
func toggle() { if let m = markAt { click(m); wait(1.5) } }
list("start")
var markAt = mark(); say("mark \(String(describing: markAt)) panel \(String(describing: panel()))")
if panel() == nil { toggle() }
look("list")
if let w = panel() { click(CGPoint(x: w.minX + 200, y: w.minY + 150)); wait(1.5) }
look("conversation")
field(); look("clicked")
for c in [0, 11, 8] as [CGKeyCode] { key(c) }; wait(0.3); look("typed-abc")
toggle(); say("closed: \(panel() == nil)"); toggle(); look("reopened")
field(); look("reopened-clicked")
click(CGPoint(x: 300, y: 500)); wait(1); say("closed by click away: \(panel() == nil)"); toggle(); look("again")
input("com.apple.inputmethod.SCIM"); input("com.apple.inputmethod.SCIM.ITABC")
field()
for c in [3, 0, 3, 2] as [CGKeyCode] { key(c) }; wait(1); look("pinyin")
key(49); wait(0.6); look("chosen")
NSWorkspace.shared.open(URL(fileURLWithPath: "/System/Applications/TextEdit.app")); wait(5)
if panel() == nil { toggle() }; look("over-textedit"); field(); look("over-textedit-clicked")
for c in [3, 0, 3, 2] as [CGKeyCode] { key(c) }; wait(1); look("over-textedit-pinyin")
