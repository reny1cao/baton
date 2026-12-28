import XCTest

/// Uses Baton on an iPhone (a simulator) as a person would, and takes pictures: in Safari,
/// onto the Home Screen, and there a conversation with the keyboard. See iphone.sh.
final class Person: XCTestCase {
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

    func testPhone() {
        continueAfterFailure = true
        safari.open(URL(string: hub + "/demo/as/lin")!)
        picture("1-safari", after: 8); write("safari", safari)
        say("the iPhone is there")
        hush()
        tap(safari, "怎么放", "Show me how"); picture("2-how", after: 3)
        if find(safari, ["从主屏幕打开 Baton"], 5) == nil { say("    the first tap did nothing"); tap(safari, "怎么放", "Show me how"); picture("2b-how", after: 5) }
        ok("it says how to put it on the Home Screen", find(safari, ["从主屏幕打开 Baton"], 5) != nil)

        hush()
        // Where the button to share is depends on the version of iOS, and on how its owner has set Safari.
        if !tap(safari, "ShareButton", "共享", "分享", "Share", wait: 3) {
            tap(safari, "MoreMenuButton", "更多", "More", "页面菜单"); picture("3-menu"); write("menu", safari)
            tap(safari, "ShareButton", "共享", "分享", "Share")
        }
        // A test Mac takes its time to fill the sheet.
        _ = find(safari, ["添加到主屏幕", "Add to Home Screen", "查看更多", "View More"], 90)
        picture("4-share", after: 1); write("share", safari)
        if find(safari, ["添加到主屏幕", "Add to Home Screen"], 1) == nil { tap(safari, "查看更多", "View More"); picture("4b-share", after: 3); write("share2", safari) }
        if find(safari, ["添加到主屏幕", "Add to Home Screen"], 5) == nil { safari.swipeUp() }
        tap(safari, "添加到主屏幕", "Add to Home Screen", wait: 20); picture("5-add", after: 5); write("add", safari)
        tap(safari, "添加", "Add", wait: 30); Thread.sleep(forTimeInterval: 5)
        XCUIDevice.shared.press(.home); picture("6-home", after: 2)
        // It lies on the first page that has room
        for _ in 0 ..< 3 where find(board, ["Baton"], 6) == nil { board.swipeLeft(); picture("6b-home", after: 2) }
        let there = tap(board, "Baton", wait: 10); ok("it is on the Home Screen", there)
        guard there, baton.wait(for: .runningForeground, timeout: 40) else { return }
        picture("7-app", after: 10); write("app", baton)

        _ = find(baton, ["结账改版"], 60) // a test Mac takes its time for this as well
        tap(baton, "打开通知", "Turn on notifications", wait: 3); picture("8-may-it", after: 2)
        // iOS itself asks then. On a test Mac that took a minute, and nothing in Baton answers while it does.
        tap(board, "允许", "Allow", wait: 120); picture("9-list", after: 1); write("list", baton)
        // Apple does not always give an iPhone that was just made an address. The page says so, and one tries again.
        for _ in 0 ..< 4 {
            Thread.sleep(forTimeInterval: 5)
            guard let again = find(baton, ["打开通知", "Turn on notifications"], 1) else { break }
            say("    notifications are not on yet"); if again.isEnabled { again.tap(); picture("9-again", after: 2) }
        }
        picture("9b-list"); write("list2", baton)
        let since = Date(); tap(baton, "结账改版"); picture("10-conversation", after: 2)
        _ = find(baton, ["返回", "Back"], 90); say("    the conversation came after \(Int(Date().timeIntervalSince(since))) s"); picture("10b-conversation")
        write("conversation", baton)
        if let field = find(baton, ["发消息", "Message"], 4) ?? Optional(baton.textViews.firstMatch), field.exists {
            field.tap(); picture("11-keyboard", after: 2)
            baton.typeText("Ship it"); picture("12-written", after: 1)
            tap(baton, "发送", "Send"); picture("13-sent", after: 2)
            let said = baton.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Ship it")).allElementsBoundByIndex.last
            ok("it stands over the field, and is not behind it", said.map { $0.frame.maxY <= field.frame.minY } ?? false)
        }
        ok("what is written arrives", get("/api/chat?id=p/jie-zhang").contains("\"x\":\"Ship it\""))
        // Back is a pull from the edge, as everywhere on an iPhone.
        baton.coordinate(withNormalizedOffset: CGVector(dx: 0.001, dy: 0.4)).press(forDuration: 0.05, thenDragTo: baton.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.4)))
        picture("14-back", after: 2)
        if find(baton, ["搜索", "Search"], 2) == nil { say("    the pull did not go back"); tap(baton, "返回", "Back"); picture("14b-back", after: 2) }
        mac("night"); picture("15-night-list", after: 4)
        let then = Date(); tap(baton, "Alex"); picture("16-night", after: 2)
        _ = find(baton, ["返回", "Back"], 60); say("    the next one came after \(Int(Date().timeIntervalSince(then))) s"); picture("16b-night")

        XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 1)
        _ = get("/demo/more"); picture("17-rings", after: 9); write("board", board)
        ok("a message rings", find(board, ["今天下午能上线吗？"], 2) != nil || board.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "上线")).count > 0)

        // A picture from somebody goes to the sheet that puts it into the album, and one is still there afterwards
        baton.activate(); _ = find(baton, ["返回", "Back"], 30); tap(baton, "返回", "Back", wait: 2); tap(baton, "Dana", wait: 20)
        mac("photo"); picture("18-photo", after: 12); write("photo", baton)
        tap(baton, "看大图", "See the picture"); picture("19-large", after: 4); write("large", baton)
        tap(baton, "保存", "Save", wait: 4)
        if find(baton, ["保存图像", "存储图像", "Save Image"], 12) == nil { tap(baton, "保存", "Save", wait: 2) }
        let sheet = find(baton, ["保存图像", "存储图像", "Save Image"], 30); picture("20-sheet", after: 1); write("sheet", baton)
        ok("a picture can be put into the album", sheet != nil)
        if let sheet { sheet.tap(); if let yes = find(board, ["允许", "Allow", "好", "OK"], 8) { yes.tap() } } else { baton.swipeDown() }
        picture("21-saved", after: 3); write("saved", baton)
        ok("and one is still in Baton", find(baton, ["返回", "Back"], 8) != nil)

        // Opened again while the server says nothing
        Thread.sleep(forTimeInterval: 5); mac("silent"); Thread.sleep(forTimeInterval: 2)
        baton.terminate(); XCUIDevice.shared.press(.home); Thread.sleep(forTimeInterval: 2)
        for _ in 0 ..< 3 where find(board, ["Baton"], 6) == nil { board.swipeLeft() }
        let tapped = Date(); tap(board, "Baton", wait: 10)
        let shown = find(baton, ["结账改版"], 30); say("    it was there \(Int(Date().timeIntervalSince(tapped))) s after the tap"); picture("22-silent", after: 0.5); write("silent", baton)
        ok("what was there last opens without a server", shown != nil)
        tap(baton, "Dana", wait: 5); picture("23-silent-talk", after: 3)
        if let field = find(baton, ["发消息", "Message"], 4) ?? Optional(baton.textViews.firstMatch), field.exists { field.tap(); baton.typeText("In a tunnel"); tap(baton, "发送", "Send") }
        picture("24-waits", after: 2); mac("back"); var came = false
        for _ in 0 ..< 12 where !came { Thread.sleep(forTimeInterval: 3); came = get("/api/chat?id=dana").contains("In a tunnel") }
        picture("25-back", after: 1); ok("what is written meanwhile goes out by itself", came)
    }
}
