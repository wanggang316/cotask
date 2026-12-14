import XCTest

@MainActor
final class ProjectMenuTests: XCTestCase {
    private let app = XCUIApplication()

    private func openProjectsFromMe() {
        app.tabBars.buttons["Me"].tap()
        let projects = app.collectionViews.buttons["Projects"]
        XCTAssertTrue(projects.waitForExistence(timeout: 3))
        capture("Me")
        projects.tap()
        XCTAssertTrue(app.navigationBars["Projects"].waitForExistence(timeout: 3))
    }

    private func menu(_ name: String) {
        let row = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", name)).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 5))
        row.press(forDuration: 1)
        XCTAssertTrue(app.buttons["Open project"].waitForExistence(timeout: 3))
    }

    private func capture(_ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }

    func testSettingsFollowThePressedProject() {
        app.launch()
        openProjectsFromMe()
        capture("Me-Projects")
        for name in ["Alpha", "Beta"] {
            menu(name)
            for action in ["Edit", "Issues", "Workflow", "Project Settings"] {
                XCTAssertTrue(app.buttons[action].exists, action)
            }
            capture("Menu-\(name)")
            app.buttons["Project Settings"].tap()
            XCTAssertTrue(app.navigationBars["Project settings"].waitForExistence(timeout: 3))
            XCTAssertEqual(app.textFields["Project name"].value as? String, name)
            capture("Settings-\(name)")
            app.buttons["Cancel"].tap()
        }
    }

    func testMemberCanReadButCannotEditWorkflow() {
        app.launchArguments = ["-member"]
        app.launch()
        openProjectsFromMe()
        menu("Beta")
        app.buttons["Project Settings"].tap()
        app.buttons["Workflow"].tap()
        let notice = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'You can read the workflow'"))
        XCTAssertTrue(notice.firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Add a state"].exists)
        capture("Member")
    }

    func testIssuesFromMeSelectsThePressedProject() {
        app.launch()
        openProjectsFromMe()
        menu("Beta")
        app.buttons["Issues"].tap()
        XCTAssertTrue(app.navigationBars["Beta"].waitForExistence(timeout: 3))
        XCTAssertTrue(app.tabBars.buttons["Issues"].isSelected)
        capture("Beta-Issues")
    }

    func testAddOnBothTabs() {
        app.launch()
        app.tabBars.buttons["Projects"].tap()
        menu("Alpha")
        app.buttons["Open project"].tap()
        for (tab, action, field) in [("Issues", "New issue", "Issue title"),
                                     ("Schedules", "New schedule", "Name, e.g. Weekly report")] {
            app.segmentedControls.buttons[tab].tap()
            let bar = app.navigationBars.firstMatch
            XCTAssertFalse(bar.buttons["Project settings"].exists)
            capture(tab)
            bar.buttons[action].tap()
            XCTAssertTrue(app.textFields[field].waitForExistence(timeout: 3))
            if tab == "Schedules" {
                let preview = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'Next: '"))
                XCTAssertTrue(preview.firstMatch.waitForExistence(timeout: 3))
            }
            capture(action)
            app.buttons["Close"].tap()
        }
    }
}

extension ProjectMenuTests {
    private func openChannel() {
        app.launch()
        app.tabBars.buttons["Projects"].tap()
        let alpha = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Alpha'")).firstMatch
        XCTAssertTrue(alpha.waitForExistence(timeout: 5))
        alpha.tap()
        XCTAssertTrue(app.buttons["Send"].waitForExistence(timeout: 5))
    }

    private var composer: XCUIElement { app.textFields.firstMatch }

    func testChannelLostReceipt() {
        continueAfterFailure = false
        app.launchEnvironment["CHANNEL_USER"] = UUID().uuidString
        openChannel()
        composer.tap()
        composer.typeText("Plan release")
        app.buttons["Send"].tap()
        XCTAssertTrue(app.staticTexts["Plan release"].waitForExistence(timeout: 2))
        XCTAssertFalse(app.buttons["Send"].isEnabled)
        capture("Sending")
        composer.typeText("Next draft")
        XCTAssertTrue(app.staticTexts["Delivery unknown"].waitForExistence(timeout: 8))
        capture("Unknown")
        app.buttons["Message actions"].tap()
        XCTAssertTrue(app.buttons["Resend"].waitForExistence(timeout: 3))
        capture("Actions")
        app.buttons["Resend"].tap()
        XCTAssertTrue(app.staticTexts["Delivery unknown"].waitForNonExistence(timeout: 5))
        XCTAssertEqual(app.staticTexts.matching(identifier: "Plan release").count, 1)
        XCTAssertEqual(composer.value as? String, "Next draft")
        capture("Delivered")
    }

    func testChannelRecoveryWithDraft() {
        continueAfterFailure = false
        app.launchEnvironment["CHANNEL_USER"] = UUID().uuidString
        app.launchArguments = ["-uploadFailure"]
        openChannel()
        let actions = app.buttons["Message actions"]
        XCTAssertTrue(actions.waitForExistence(timeout: 5))
        capture("Upload-failed")
        app.terminate()
        app.launchArguments = ["-unreadableRecord"]
        openChannel()
        XCTAssertTrue(actions.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["notes.txt"].exists)
        XCTAssertTrue(app.staticTexts["Could not read some saved messages."].exists)
        capture("Partial-recovery")
        composer.tap()
        composer.typeText("Next draft")
        capture("Restored")
        actions.tap()
        app.buttons["Edit"].tap()
        XCTAssertTrue(app.buttons["Remove notes.txt"].waitForExistence(timeout: 3))
        capture("Editor")
        app.buttons["Remove notes.txt"].tap()
        app.buttons["Cancel"].tap()
        XCTAssertTrue(app.staticTexts["notes.txt"].waitForExistence(timeout: 3))
        XCTAssertEqual(composer.value as? String, "Next draft")
        capture("Cancelled")
        actions.tap()
        app.buttons["Edit"].tap()
        let editor = app.textViews["Message"]
        XCTAssertEqual(editor.value as? String, "Read this")
        editor.tap()
        editor.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.03)).tap()
        editor.typeText(" again")
        XCTAssertEqual(editor.value as? String, "Read this again")
        app.navigationBars.buttons["Send"].tap()
        XCTAssertTrue(app.staticTexts["Read this again"].waitForExistence(timeout: 5))
        XCTAssertEqual(composer.value as? String, "Next draft")
        capture("Edited")
        actions.tap()
        app.buttons["Delete"].tap()
        XCTAssertTrue(actions.waitForNonExistence(timeout: 3))
        XCTAssertEqual(composer.value as? String, "Next draft")
        capture("Deleted")
    }
}
