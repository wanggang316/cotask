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

    private func drag(from x: CGFloat, to endX: CGFloat, endY: CGFloat = 0.5) {
        let start = app.coordinate(withNormalizedOffset: CGVector(dx: x, dy: 0.5))
        let end = app.coordinate(withNormalizedOffset: CGVector(dx: endX, dy: endY))
        start.press(forDuration: 0.05, thenDragTo: end)
    }

    private func openBetaChannel() {
        app.launch()
        app.tabBars.buttons["Projects"].tap()
        let beta = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Beta'")).firstMatch
        XCTAssertTrue(beta.waitForExistence(timeout: 5))
        beta.tap()
        let button = app.buttons["Project Beta"]
        XCTAssertTrue(button.waitForExistence(timeout: 3))
    }

    func testChannelScrollAndIncompleteSwipes() {
        openBetaChannel()
        let button = app.buttons["Project Beta"]
        drag(from: 0.7, to: 0.1)
        XCTAssertTrue(button.isHittable)
        drag(from: 0.99, to: 0.93)
        XCTAssertTrue(button.isHittable)
        let scrollToEnd = app.buttons["Scroll to the end"]
        XCTAssertFalse(scrollToEnd.exists)
        drag(from: 0.99, to: 0.84, endY: 0.85)
        XCTAssertTrue(scrollToEnd.waitForExistence(timeout: 3))
        XCTAssertTrue(button.isHittable)
        capture("Channel-Scrolled")
        drag(from: 0.01, to: 0.85)
        XCTAssertTrue(app.navigationBars["Projects"].waitForExistence(timeout: 3))
    }

    func testChannelFromIssuesReturnsToIssues() {
        app.launch()
        app.tabBars.buttons["Issues"].tap()
        let bot = app.buttons["Bot"]
        for useSwipe in [false, true] {
            XCTAssertTrue(bot.waitForExistence(timeout: 3))
            bot.tap()
            let issues = app.buttons["Issues of Alpha"]
            XCTAssertTrue(issues.waitForExistence(timeout: 3))
            if useSwipe { drag(from: 0.99, to: 0.25) } else { issues.tap() }
            XCTAssertTrue(bot.waitForExistence(timeout: 3))
            XCTAssertTrue(app.navigationBars["Alpha"].exists)
        }
    }

    func testChannelProjectNavigation() {
        openBetaChannel()
        let button = app.buttons["Project Beta"]
        capture("Channel")

        for entry in ["Button", "Swipe"] {
            if entry == "Button" { button.tap() } else { drag(from: 0.99, to: 0.25) }
            guard app.segmentedControls.buttons["Schedules"].waitForExistence(timeout: 3) else {
                return XCTFail("Missing project details after \(entry)")
            }
            XCTAssertTrue(app.navigationBars["Beta"].exists)
            capture("Details-\(entry)")
            drag(from: 0.01, to: 0.85)
            XCTAssertTrue(button.waitForExistence(timeout: 3))
        }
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
