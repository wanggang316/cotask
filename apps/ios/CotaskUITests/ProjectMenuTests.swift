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
