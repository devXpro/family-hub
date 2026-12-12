import XCTest

/// The setup sheet and a module form's sheet are taller than the screen once the keyboard is up (`-fakeLongForms YES`
/// adds six text fields to each). The field being typed in must stay in view: fully above the pinned submit button,
/// which in turn stays above the keyboard and tappable, and nothing jumps once the keyboard has settled. Screenshots
/// are attached and written to `$FH_SHOTS_DIR` when the runner has it (`TEST_RUNNER_FH_SHOTS_DIR=<dir> xcodebuild
/// test …`).
@MainActor
final class KeyboardSafeFormUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testTheLastFieldOfALongFormIsNotCoveredBySubmit() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeLongForms", "YES",
                                         "-fakeTabForm", "school:portal_login"])
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15))
        tab.tap()
        XCTAssertTrue(app.navigationBars["Portal login"].waitForExistence(timeout: 10))
        try assertLastFieldIsClear(app, last: "field.extra6", submit: "form.submit", shot: "form")
    }

    /// The short form: it fits above the keyboard, but not above the keyboard and the button, and then there is
    /// nothing to scroll. The password and the sentence under it must still clear the button.
    func testTheShortLoginFormIsNotCoveredBySubmit() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeTabForm", "school:portal_login"])
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15))
        tab.tap()
        XCTAssertTrue(app.navigationBars["Portal login"].waitForExistence(timeout: 10))
        let submit = app.buttons["form.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 10))
        useLetterKeyboard(app)
        let password = app.secureTextFields["field.password"]
        if !password.waitForExistence(timeout: 15) { shoot("UXF1-debug-no-password") }
        XCTAssertTrue(password.exists, "the password field shows")
        // The first field has focus, so the keyboard is up, and the password's row is only half in view above the
        // button (its label shows, its box is below the list). Tap the label, which is part of the row: the list
        // moves the whole row into view.
        shoot("UXF1-login-keyboard-up")
        let label = app.collectionViews["form.list"].staticTexts["Password"]
        XCTAssertTrue(label.exists, "the password's label shows")
        label.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.3)).tap()
        UITestLaunch.pause(2)
        shoot("UXF1-login-password-focused")
        let hint = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'Encrypted'")).firstMatch
        XCTAssertTrue(hint.exists, "the sentence under the password")
        let list = app.collectionViews["form.list"]
        XCTAssertTrue(list.exists)
        XCTAssertLessThanOrEqual(password.frame.maxY, app.keyboards.firstMatch.frame.minY + 0.5,
                                 "the password is above the keyboard (Save is in the top bar)")
        XCTAssertLessThanOrEqual(hint.frame.maxY, list.frame.maxY + 0.5,
                                 "the password's sentence is inside the list's visible part: \(hint.frame) vs \(list.frame)")
        XCTAssertLessThanOrEqual(password.frame.maxY, list.frame.maxY + 0.5, "the password field is in view")
        XCTAssertLessThanOrEqual(submit.frame.maxY, app.keyboards.firstMatch.frame.minY + 0.5)
        XCTAssertTrue(submit.exists)
    }

    func testTheLastFieldOfALongSetupIsNotCoveredBySubmit() throws {
        let (app, _) = UITestLaunch.app(["-fakeHub", "default", "-fakeLongForms", "YES",
                                         "-fakeTabPins", "empty", "-servicesOpen", "school", "-servicesSheet", "setup"])
        try assertLastFieldIsClear(app, last: "field.extra6", submit: "setup.submit", shot: "setup")
    }

    // MARK: Helpers

    /// Scrolls to the last field, taps it, and checks the sheet's layout with the keyboard up.
    private func assertLastFieldIsClear(_ app: XCUIApplication, last: String, submit: String, shot: String) throws {
        let submitButton = app.buttons[submit]
        XCTAssertTrue(submitButton.waitForExistence(timeout: 10), "the pinned submit button shows")
        useLetterKeyboard(app)
        let field = app.textFields[last]
        // The first field has focus already, so the keyboard is up while the person scrolls down.
        var tries = 0
        while !(field.exists && field.isHittable) && tries < 8 {
            scroll(app)
            tries += 1
        }
        if !field.exists { shoot("UXF1-debug-\(shot)-no-last-field") }
        XCTAssertTrue(field.waitForExistence(timeout: 5), "the last field is in the list (lists: \(app.collectionViews.count))")
        UITestLaunch.pause(1)
        shoot("UXF1-\(shot)-before-tap")
        field.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 15), "the keyboard is up")
        UITestLaunch.pause(2)
        shoot("UXF1-\(shot)-last-field-focused")

        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.exists, "the keyboard is up")
        let settled = (field.frame, submitButton.frame)
        XCTAssertTrue(field.isHittable, "the focused field is not covered")
        let list = app.collectionViews["\(shot).list"]
        XCTAssertTrue(list.exists)
        // A module's form has Save in its top bar; the setup sheet's button is pinned under the list.
        if submit == "setup.submit" {
            XCTAssertLessThanOrEqual(list.frame.maxY, submitButton.frame.minY + 0.5, "the list ends above the button")
        } else {
            XCTAssertLessThanOrEqual(field.frame.maxY, keyboard.frame.minY + 0.5, "the field is above the keyboard")
        }
        if submit == "setup.submit" {
            XCTAssertLessThanOrEqual(field.frame.maxY, list.frame.maxY + 0.5,
                                     "the focused field is inside the list's visible part: \(field.frame) vs \(list.frame)")
        }
        XCTAssertLessThanOrEqual(submitButton.frame.maxY, keyboard.frame.minY + 0.5,
                                 "the submit button stays above the keyboard")
        XCTAssertTrue(submitButton.exists && submitButton.isHittable, "the submit button is reachable")

        // No jumping: the layout is the same a moment later, and after typing.
        UITestLaunch.pause(1)
        field.typeText("x")
        UITestLaunch.pause(1)
        XCTAssertEqual(field.frame, settled.0, "the field does not move")
        XCTAssertEqual(submitButton.frame, settled.1, "the button does not move")
        XCTAssertEqual(app.state, .runningForeground)
    }

    /// Drags the sheet's content up by a fifth of the screen, from a point above the keyboard that is inside the
    /// sheet (the tab's own list is behind it, so no query for "the list" can tell them apart).
    private func scroll(_ app: XCUIApplication) {
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
        let to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25))
        from.press(forDuration: 0.05, thenDragTo: to)
        UITestLaunch.pause(0.5)
    }

    /// The simulator remembers the last keyboard it showed: a run that ended on the emoji keyboard would start the
    /// next on it. The layout is checked with the letters.
    private func useLetterKeyboard(_ app: XCUIApplication) {
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 15), "the keyboard is up")
        // The emoji keyboard has a "FREQUENTLY USED" header; its "ABC" key is not exposed: it is at the bottom left.
        // (Never tap there on the letters keyboard: that is the key that switches to emoji.)
        let emoji = app.keyboards.descendants(matching: .any).matching(NSPredicate(format: "label == 'FREQUENTLY USED'"))
        if emoji.firstMatch.exists {
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.107, dy: 0.959)).tap()
            UITestLaunch.pause(1)
        }
    }

    private func shoot(_ name: String) {
        let shot = XCUIScreen.main.screenshot()
        let attachment = XCTAttachment(screenshot: shot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["FH_SHOTS_DIR"], !dir.isEmpty {
            try? shot.pngRepresentation.write(to: URL(filePath: dir).appending(path: "\(name).png"))
        }
    }
}
