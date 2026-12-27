import XCTest

/// Uses Baton on an iPhone (a simulator) as a person would, and takes pictures: in Safari,
/// onto the Home Screen, and there a conversation with the keyboard. See iphone.sh.
final class Show: XCTestCase {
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
        ask("open " + url)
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
    /// The first page that a new iPhone opens is covered by what Safari explains.
    func insist(_ url: String, _ name: String) -> Bool { for _ in 0 ..< 3 where install(url, name) { return true }; return false }
    func start(_ name: String) -> Bool {
        XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 2)
        for _ in 0 ..< 3 where find(board, [name], 5) == nil { board.swipeLeft() }
        let there = tap(board, name, wait: 8); ok("on the Home Screen: " + name, there)
        if there { let up = baton.wait(for: .runningForeground, timeout: 40); say("    up: \(up) \(baton.state.rawValue)") }
        for _ in 0 ..< 3 where there && !baton.searchFields.firstMatch.waitForExistence(timeout: 40) { say("    again"); baton.terminate(); tap(board, name) }
        Thread.sleep(forTimeInterval: 3); picture("start-" + name, after: 0); return there
    }
    /// Has the Mac do something, and waits until it did.
    func ask(_ what: String) {
        let f = "\(out)/do.ask"
        try? (what + "\n").write(toFile: f, atomically: true, encoding: .utf8)
        for _ in 0 ..< 200 where FileManager.default.fileExists(atPath: f) { Thread.sleep(forTimeInterval: 0.1) }
    }
    func at(_ x: Double, _ y: Double) -> XCUICoordinate { baton.coordinate(withNormalizedOffset: CGVector(dx: x, dy: y)) }
    func drag(_ from: Double, _ to: Double, slow: Bool) {
        at(0.55, from).press(forDuration: 0.05, thenDragTo: at(0.55, to), withVelocity: slow ? 160 : 2600, thenHoldForDuration: slow ? 0.4 : 0)
    }
    func testShow() {
        continueAfterFailure = true
        let old = insist("http://localhost:7998/demo/as/lin", "Old"), new = insist("http://localhost:7999/demo/as/lin", "New")
        for (name, there) in [("Old", old), ("New", new)] where there {
            ask("light"); _ = start(name)
            tap(baton, "以后再说", "Not now", wait: 3)
            picture(name + "-1list"); write(name + "-list", baton)
            for _ in 0 ..< 3 { // the first keyboard of a new iPhone takes long
                if let f = Optional(baton.searchFields.firstMatch), f.exists { f.tap() }
                let up = baton.keyboards.firstMatch.waitForExistence(timeout: 12); say("    keyboard: \(up)")
                tap(baton, "清除", "Clear", "完成", "Done", wait: 2); Thread.sleep(forTimeInterval: 1)
                if up { break }
            }
            ask("film " + name)
            Thread.sleep(forTimeInterval: 1)
            drag(0.75, 0.45, slow: true); picture(name + "-2slid", after: 0.3)
            drag(0.75, 0.25, slow: false); Thread.sleep(forTimeInterval: 1.5)
            drag(0.3, 0.85, slow: false); Thread.sleep(forTimeInterval: 1); drag(0.3, 0.85, slow: false); Thread.sleep(forTimeInterval: 1.5)
            drag(0.3, 0.6, slow: true); Thread.sleep(forTimeInterval: 1)
            if let f = Optional(baton.searchFields.firstMatch), f.waitForExistence(timeout: 5) {
                f.tap(); picture(name + "-3search", after: 1.5); baton.typeText("sys"); picture(name + "-4found", after: 2)
                write(name + "-found", baton)
                tap(baton, "清除", "Clear"); picture(name + "-4cleared", after: 1); if name == "New" { tap(baton, "清除", "Clear") }; Thread.sleep(forTimeInterval: 1)
                if name == "Old" { tap(baton, "完成", "Done", wait: 2) }
                picture(name + "-5left")
            }
            tap(baton, "结账改版"); picture(name + "-6chat", after: 2); write(name + "-chat", baton)
            drag(0.35, 0.6, slow: true); picture(name + "-7slid", after: 0.2); drag(0.35, 0.55, slow: true); picture(name + "-7bslid", after: 0.2)
            drag(0.3, 0.75, slow: false); Thread.sleep(forTimeInterval: 1.5); drag(0.3, 0.75, slow: false); Thread.sleep(forTimeInterval: 1); picture(name + "-8first")
            drag(0.7, 0.2, slow: false); Thread.sleep(forTimeInterval: 1.5)
            tap(baton, "返回", "Back"); Thread.sleep(forTimeInterval: 2)
            tap(baton, "结账改版"); Thread.sleep(forTimeInterval: 1.5); tap(baton, "返回", "Back"); picture(name + "-9back")
            ask("cut")
            ask("dark"); picture(name + "-dark-list", after: 2); drag(0.75, 0.55, slow: true); picture(name + "-dark-slid", after: 0.3); drag(0.3, 0.9, slow: false); Thread.sleep(forTimeInterval: 1)
            tap(baton, "结账改版"); Thread.sleep(forTimeInterval: 1); drag(0.35, 0.6, slow: true); picture(name + "-dark-chat")
            tap(baton, "返回", "Back"); baton.terminate(); _ = start(name); picture(name + "-dark-start"); tap(baton, "结账改版"); picture(name + "-dark-start-chat")
            tap(baton, "返回", "Back"); ask("light"); picture(name + "-light-again")
            ask("largest"); baton.terminate(); _ = start(name); picture(name + "-largest-list"); tap(baton, "结账改版"); picture(name + "-largest-chat", after: 2); tap(baton, "返回", "Back"); ask("usual")
            baton.terminate(); _ = start(name)
        }
        // The hub is gone
        ask("gone"); _ = start("New"); picture("New-off-list", after: 8); drag(0.3, 0.6, slow: true)
        tap(baton, "结账改版"); picture("New-off-chat", after: 4)
    }
    /// What the strip behind the clock does when the iPhone turns dark while the app is open
    func testDark() {
        continueAfterFailure = true
        for (name, port) in [("Strip", 7996), ("Both", 7995), ("Again", 7994)] where insist("http://localhost:\(port)/demo/as/lin", name) {
            ask("light"); baton.terminate(); _ = start(name); picture(name + "-light")
            ask("dark"); picture(name + "-dark", after: 4); tap(baton, "结账改版"); picture(name + "-dark-chat", after: 2); tap(baton, "返回", "Back"); picture(name + "-dark-back")
            XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 2); _ = start(name); picture(name + "-dark-again")
            baton.terminate(); _ = start(name); picture(name + "-dark-start")
            ask("light"); picture(name + "-light-after", after: 2)
            XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 2); ask("dark"); Thread.sleep(forTimeInterval: 2); _ = start(name); picture(name + "-dark-away"); ask("light")
        }
    }
}
