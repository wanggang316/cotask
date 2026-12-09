import XCTest

final class ShotsTests: XCTestCase {
    let app = XCUIApplication()
    var mode: String { ProcessInfo.processInfo.environment["SHOT_MODE"] ?? "light" }

    func shot(_ name: String) {
        sleep(1)
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = "\(name)-\(mode)"
        a.lifetime = .keepAlways
        add(a)
    }

    func login() {
        app.launchArguments = ["-appearance", mode]
        app.launch()
        let email = app.textFields.matching(NSPredicate(format: "placeholderValue == %@", "you@example.com")).firstMatch
        if email.waitForExistence(timeout: 5) {
            email.tap(); email.typeText("alex@example.com")
            let pw = app.secureTextFields.firstMatch
            pw.tap(); pw.typeText("secret123")
            app.buttons["Sign in"].tap()
        }
        XCTAssertTrue(app.buttons["Issues"].waitForExistence(timeout: 15))
    }

    func testShots() {
        continueAfterFailure = true
        login()
        // Issue detail
        sleep(2)
        app.tabBars.buttons["Issues"].tap()
        let row = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Polish the issue")).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        row.tap()
        sleep(3)
        shot("issue-0-top")
        let h = XCTAttachment(string: app.debugDescription); h.name = "tree-issue"; h.lifetime = .keepAlways; add(h)
        let scroll = app.scrollViews.firstMatch
        scroll.swipeUp(velocity: 600)
        sleep(1)
        shot("issue-1-scroll1")
        scroll.swipeUp(velocity: 600)
        sleep(1)
        shot("issue-2-scroll2")
        scroll.swipeUp(velocity: 600)
        sleep(1)
        shot("issue-3-scroll3")
        scroll.swipeUp(velocity: 600)
        sleep(1)
        shot("issue-4-scroll4")
        // Composer with a few lines
        let field = app.textFields.allElementsBoundByIndex.last ?? app.textViews.firstMatch
        field.tap()
        field.typeText("The plus and the send buttons should stay at the bottom when the text grows to three lines, like this long comment does.")
        sleep(1)
        shot("issue-5-composer-multiline")
        app.swipeDown(velocity: 300)
        // Chat
        app.navigationBars.buttons.firstMatch.tap()
        sleep(1)
        app.tabBars.buttons["Chat"].firstMatch.tap()
        sleep(3)
        shot("chat-0-new")
        let chatField = app.textFields.allElementsBoundByIndex.last ?? app.textViews.firstMatch
        chatField.tap()
        chatField.typeText("Summarize the open pull requests of Cotask and tell me which ones have failed checks right now.")
        sleep(1)
        shot("chat-1-multiline")
        app.terminate()
        app.launch()
        // Project channel
        XCTAssertTrue(app.tabBars.buttons["Projects"].waitForExistence(timeout: 10))
        sleep(2)
        app.tabBars.buttons["Projects"].tap()
        sleep(2)
        let h2 = XCTAttachment(string: app.debugDescription); h2.name = "tree-projects"; h2.lifetime = .keepAlways; add(h2)
        let proj = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "bot-status")).firstMatch
        XCTAssertTrue(proj.waitForExistence(timeout: 10))
        proj.tap()
        sleep(3)
        shot("channel-0")
        let chField = app.textFields.allElementsBoundByIndex.last ?? app.textViews.firstMatch
        chField.tap()
        chField.typeText("Which issues of Cotask are waiting for a review, and who owns each of them now?")
        sleep(1)
        shot("channel-1-multiline")
        print(app.debugDescription)
    }
}
