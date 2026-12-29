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

    func testOwnerWork() {
        app.launchArguments = ["-draft", "-ownerWork"]
        openChannel()
        for label in ["Owner queued", "Owner active", "Waiting for input", "Owner failed"] {
            XCTAssertTrue(app.staticTexts[label].waitForExistence(timeout: 5))
        }
        capture("Owner-Work")
    }

    func testPartialHandoffRecovery() {
        continueAfterFailure = false
        app.launchArguments = ["-draft", "-partial"]
        openChannel()
        XCTAssertTrue(app.staticTexts["Owner unavailable"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["ALP-1"].exists)
        XCTAssertFalse(app.staticTexts["ALP-2"].exists)
        capture("Partial-failure")
        app.terminate()
        app.launchArguments.append("-restored")
        openChannel()
        XCTAssertTrue(app.staticTexts["Draft with owner"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["ALP-1"].exists)
        XCTAssertTrue(app.staticTexts["ALP-2"].exists)
        XCTAssertFalse(app.staticTexts["Owner unavailable"].exists)
        capture("Partial-recovered")
    }

    func testChannelDestinations() {
        continueAfterFailure = false
        app.launchArguments = ["-draft", "-routes"]
        openChannel()
        XCTAssertTrue(app.staticTexts["Needs a destination"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["ALP-1"].exists)
        XCTAssertTrue(app.staticTexts["ALP-2"].exists)
        XCTAssertTrue(app.buttons["New issue"].exists)
        XCTAssertFalse(app.staticTexts["Duplicate action"].exists)
        capture("Split-and-choice")
        app.buttons.matching(NSPredicate(format: "label CONTAINS 'Fix export'")).firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Sent to issue"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["New issue"].exists)
        capture("Forwarded")
    }

    func testChannelNewDestination() {
        continueAfterFailure = false
        app.launchArguments = ["-draft", "-routes"]
        openChannel()
        XCTAssertTrue(app.buttons["New issue"].waitForExistence(timeout: 5))
        app.buttons["New issue"].tap()
        XCTAssertTrue(app.staticTexts["ALP-3"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["Needs a destination"].exists)
        capture("New-Draft")
    }

    func testDraftReceipt() {
        app.launchArguments = ["-draft", "-receipt"]
        openChannel()
        XCTAssertTrue(app.staticTexts["Export fails on an empty board."].waitForExistence(timeout: 3))
        XCTAssertFalse(app.buttons["ALP-1"].exists)
        capture("Draft-Receipt")
    }

    func testDraftHandoff() {
        app.launchArguments = ["-draft"]
        app.launch()
        app.tabBars.buttons["Issues"].tap()
        let draft = app.buttons["Draft, 1 issues"]
        XCTAssertTrue(draft.waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Backlog, 1 issues"].exists)
        let task = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'Fix export'")).firstMatch
        XCTAssertFalse(task.exists)
        capture("Draft-Collapsed")
        draft.tap()
        XCTAssertTrue(task.waitForExistence(timeout: 3))
        capture("Draft-Expanded")
        app.buttons["Bot"].tap()
        let action = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'owner for clarification'")).firstMatch
        XCTAssertTrue(action.waitForExistence(timeout: 5))
        capture("Draft-Handoff")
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

extension ProjectMenuTests {
    private func openChannel(hasBot: Bool = true) {
        app.launch()
        app.tabBars.buttons["Projects"].tap()
        let alpha = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Alpha'")).firstMatch
        XCTAssertTrue(alpha.waitForExistence(timeout: 5))
        alpha.tap()
        if hasBot {
            XCTAssertTrue(app.buttons["Send"].waitForExistence(timeout: 5))
        } else {
            XCTAssertTrue(noBot.waitForExistence(timeout: 5))
        }
    }

    private var noBot: XCUIElement {
        app.staticTexts["This project has no bot. Choose one in the workflow of the project."]
    }

    func testSplitReply() {
        continueAfterFailure = false
        app.launchEnvironment["CHANNEL_USER"] = "draft-user"
        app.launchArguments = ["-draft", "-quote", "-splitReply"]
        openChannel()
        app.descendants(matching: .any)["reply-1"].tap()
        let second = app.buttons["ALP-2 · Fix search."]
        XCTAssertTrue(second.waitForExistence(timeout: 3))
        capture("Reply-Parts")
        second.tap()
        XCTAssertTrue(app.buttons["Cancel reply"].waitForExistence(timeout: 3))
        capture("Reply-Second")
    }

    func testQuotedReplyWithoutBot() {
        continueAfterFailure = false
        app.launchEnvironment["CHANNEL_USER"] = "draft-user"
        app.launchArguments = ["-draft", "-quote", "-noBot"]
        openChannel(hasBot: false)
        let reply = app.buttons["reply-2"]
        XCTAssertTrue(reply.waitForExistence(timeout: 5))
        reply.tap()
        let cancel = app.buttons["Cancel reply"]
        XCTAssertTrue(cancel.waitForExistence(timeout: 3))
        cancel.tap()
        XCTAssertTrue(noBot.waitForExistence(timeout: 3))
        XCTAssertFalse(app.buttons["Send"].exists)
        capture("NoBot-Cancel")
        reply.tap()
        composer.tap()
        composer.typeText("CSV")
        capture("NoBot-Reply")
        app.buttons["Send"].tap()
        XCTAssertTrue(app.buttons["reply-3"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["CSV"].exists)
        XCTAssertTrue(noBot.exists)
        capture("NoBot-Sent")
    }

    private var composer: XCUIElement { app.textFields.firstMatch }

    func testQuotedReply() {
        continueAfterFailure = false
        app.launchEnvironment["CHANNEL_USER"] = "draft-user"
        app.launchArguments = ["-draft", "-quote"]
        openChannel()
        XCTAssertTrue(app.staticTexts["Owner · ALP-1"].waitForExistence(timeout: 5))
        capture("Owner-Question")
        app.buttons["reply-1"].tap()
        let cancel = app.buttons["Cancel reply"]
        XCTAssertTrue(cancel.waitForExistence(timeout: 3))
        capture("Reply-Source")
        cancel.tap()
        XCTAssertTrue(cancel.waitForNonExistence(timeout: 3))
        app.buttons["reply-2"].tap()
        composer.tap()
        composer.typeText("CSV")
        capture("Reply-Question")
        app.buttons["Send"].tap()
        XCTAssertTrue(app.buttons["reply-3"].waitForExistence(timeout: 5))
        XCTAssertFalse(cancel.exists)
        XCTAssertTrue(app.staticTexts["CSV"].exists)
        capture("Reply-Sent")
    }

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
