import XCTest

/// Uses Baton on an iPhone (a simulator) as a person would, and takes pictures: in Safari,
/// onto the Home Screen, and there a conversation with the keyboard. See iphone.sh.
final class Lab: XCTestCase {
    let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
    let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    let baton = XCUIApplication(bundleIdentifier: "com.apple.webapp")
    let out = ProcessInfo.processInfo.environment["OUT"] ?? "/tmp/iphone"
    let hub = "http://localhost:7999"

    func say(_ s: String) { print("@@ " + s) }
    func ok(_ what: String, _ yes: Bool) { say((yes ? "ok  " : "NO  ") + what) }
    func picture(_ name: String, after: TimeInterval = 1.5) {
        Thread.sleep(forTimeInterval: after)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(out)/\(name).png"))
    }
    /// What there is to press, for whoever has to change this.
    func write(_ name: String, _ app: XCUIApplication) {
        try? app.debugDescription.write(toFile: "\(out)/\(name).txt", atomically: true, encoding: .utf8)
    }
    func find(_ app: XCUIApplication, _ names: [String], _ wait: TimeInterval = 8) -> XCUIElement? {
        let end = Date() + wait
        repeat {
            for n in names {
                let all = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@ OR identifier == %@ OR label BEGINSWITH %@ OR label BEGINSWITH %@", n, n, n + "，", n + " "))
                for i in 0 ..< min(all.count, 4) where all.element(boundBy: i).isHittable { return all.element(boundBy: i) }
            }
            Thread.sleep(forTimeInterval: 0.4)
        } while Date() < end
        return nil
    }
    @discardableResult func tap(_ app: XCUIApplication, _ names: String..., wait: TimeInterval = 8) -> Bool {
        guard let e = find(app, names, wait) else { say("    not on the screen: \(names)"); write("missing-" + names[0], app); return false }
        // A slow Mac shows a sheet before it has filled it, with its button still asleep.
        let end = Date() + 90
        while e.exists, !e.isEnabled, Date() < end { Thread.sleep(forTimeInterval: 0.5) }
        e.tap()
        return true
    }
    /// A new iPhone explains Safari's buttons once, and takes the first tap for that.
    func hush() { if let x = find(safari, ["xmark.circle.fill"], 4) { x.tap(); Thread.sleep(forTimeInterval: 1.5) } }
    func get(_ path: String) -> String {
        var r = URLRequest(url: URL(string: hub + path)!)
        r.setValue("Basic " + Data("lin@t.i:right".utf8).base64EncodedString(), forHTTPHeaderField: "Authorization")
        r.setValue("application/json", forHTTPHeaderField: "Accept")
        var said = ""
        let done = expectation(description: path)
        URLSession.shared.dataTask(with: r) { d, _, _ in said = String(data: d ?? Data(), encoding: .utf8) ?? ""; done.fulfill() }.resume()
        wait(for: [done], timeout: 40)
        return said
    }

    /// Asks for something that only the Mac around this iPhone can do.
    func mac(_ what: String) { try? "".write(toFile: "\(out)/\(what).ask", atomically: true, encoding: .utf8) }

    func install(_ url: String, _ name: String) -> Bool {
        XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 1)
        try? url.write(toFile: "\(out)/open.ask", atomically: true, encoding: .utf8)
        _ = safari.wait(for: .runningForeground, timeout: 60); Thread.sleep(forTimeInterval: 6); hush()
        if !tap(safari, "ShareButton", "共享", "分享", "Share", wait: 3) {
            tap(safari, "MoreMenuButton", "更多", "More", "页面菜单")
            tap(safari, "ShareButton", "共享", "分享", "Share")
        }
        _ = find(safari, ["添加到主屏幕", "Add to Home Screen", "查看更多", "View More"], 90)
        if find(safari, ["添加到主屏幕", "Add to Home Screen"], 1) == nil { tap(safari, "查看更多", "View More"); Thread.sleep(forTimeInterval: 2) }
        if find(safari, ["添加到主屏幕", "Add to Home Screen"], 5) == nil { safari.swipeUp() }
        tap(safari, "添加到主屏幕", "Add to Home Screen", wait: 20); Thread.sleep(forTimeInterval: 4)
        picture("add-" + name, after: 0)
        tap(safari, "添加", "Add", wait: 30); Thread.sleep(forTimeInterval: 4)
        return start(name)
    }
    func start(_ name: String) -> Bool {
        XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 2)
        for _ in 0 ..< 3 where find(board, [name], 5) == nil { board.swipeLeft() }
        let there = tap(board, name, wait: 8); ok("on the Home Screen: " + name, there)
        if there { let up = baton.wait(for: .runningForeground, timeout: 40); say("    up: \(up) \(baton.state.rawValue)") }
        Thread.sleep(forTimeInterval: 6); picture("start-" + name, after: 0); return there
    }
    func testLab() {
        continueAfterFailure = true
        for v in ["default", "none", "black-translucent"] {
            guard install("http://localhost:7997/" + v, "Lab " + v) else { continue }
            picture(v + "-0", after: 1); write(v, baton)
            baton.swipeUp(); picture(v + "-1scrolled")
            for b in ["Btheme", "Bbody", "Bfixed", "Bfixed2", "Bgrad", "Bgone", "Bdark"] { tap(baton, b); picture(v + "-" + b) }
        }
        for (id, n) in [("com.apple.MobileSMS", "messages"), ("com.apple.reminders", "reminders"), ("com.apple.Preferences", "settings"), ("com.apple.DocumentsApp", "files"), ("com.apple.MobileAddressBook", "contacts"), ("com.apple.Passwords", "passwords")] {
            let a = XCUIApplication(bundleIdentifier: id); a.launch(); picture("apple-" + n, after: 5)
            for _ in 0 ..< 3 { if let c = find(a, ["继续", "Continue", "好", "以后"], 2) { c.tap(); Thread.sleep(forTimeInterval: 2) } }
            picture("apple-" + n + "-2", after: 2); write("apple-" + n, a)
            if n == "messages" {
                let c = a.cells.firstMatch; if c.exists { c.tap(); picture("apple-messages-3", after: 3); write("apple-messages-3", a); a.swipeDown(); picture("apple-messages-4") }
            } else { a.swipeUp(); picture("apple-" + n + "-3") }
        }
    }
}
