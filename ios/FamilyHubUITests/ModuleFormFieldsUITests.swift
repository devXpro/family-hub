import XCTest

/// The fields of a module's form are drawn with a visible input and a placeholder (a login sealed to the module is a
/// plain visible field; only passwords are dotted), and a tap anywhere in the box focuses it.
/// Screenshots are written to `$FH_SHOTS_DIR` when the runner has it, named `UXF2-<$FH_SHOT_PHASE>-…` (default
/// `after`): `TEST_RUNNER_FH_SHOTS_DIR=<dir> TEST_RUNNER_FH_SHOT_PHASE=before xcodebuild test …`.
/// The class is named to run after `KeyboardSafeFormUITests`: the fake hub shows its saved snapshot first, and the one
/// `DeviceFormUITests` leaves has "Save a login" instead of "Portal login", so `-fakeTabForm` would find no action.
@MainActor
final class ModuleFormFieldsUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testTheLoginFormShowsItsInputs() throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakeSealedLogin", "YES",
                                           "-fakeTabForm", "school:portal_login"])
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15))
        tab.tap()
        XCTAssertTrue(app.navigationBars["Portal login"].waitForExistence(timeout: 10))
        let site = app.textFields["field.site"]
        XCTAssertTrue(site.waitForExistence(timeout: 5))
        useLetterKeyboard(app)
        UITestLaunch.pause(1)
        shoot("form-login")

        // The login is sealed on send, but it is a visible field, not a dotted one.
        XCTAssertTrue(app.textFields["field.login"].exists, "a sealed login is a normal text field")
        XCTAssertFalse(app.secureTextFields["field.login"].exists)
        XCTAssertEqual(app.textFields["field.login"].placeholderValue, "Enter or pick from Passwords")

        // The whole box is the tap area: a tap in its padding, right of the text, puts the cursor in the field.
        let login = app.textFields["field.login"]
        let frame = login.frame
        app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: frame.maxX + 6, dy: frame.midY)).tap()
        UITestLaunch.pause(1)
        XCTAssertEqual(login.value(forKey: "hasKeyboardFocus") as? Bool, true, "a tap on the box focuses the input")
        login.typeText("alice")
        UITestLaunch.pause(1)
        shoot("form-login-typed")
        XCTAssertEqual(login.value as? String, "alice", "visible text, not dots")
        // With the keyboard up the list is short: the password is a drag away.
        let password = app.secureTextFields["field.password"]
        for _ in 0..<3 where !password.exists {
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25)))
            UITestLaunch.pause(0.5)
        }
        XCTAssertTrue(password.waitForExistence(timeout: 5), "a password is a secure field")
        XCTAssertEqual(password.placeholderValue, "Enter or pick from Passwords")
        XCTAssertTrue(app.textFields["field.alias"].exists || app.textFields["field.alias"].waitForExistence(timeout: 3))
        XCTAssertEqual(UITestLaunch.received(log), [], "nothing is sent by typing")
    }

    /// The simulator remembers the last keyboard it showed; a run that ended on the emoji keyboard would start the next
    /// on it. The emoji keyboard has a "FREQUENTLY USED" header and its "ABC" key is not exposed: it is at the bottom
    /// left (never tap there on the letters keyboard: that is the key that switches to emoji).
    private func useLetterKeyboard(_ app: XCUIApplication) {
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 15), "the keyboard is up")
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
        let env = ProcessInfo.processInfo.environment
        if let dir = env["FH_SHOTS_DIR"], !dir.isEmpty {
            let phase = env["FH_SHOT_PHASE"].flatMap { $0.isEmpty ? nil : $0 } ?? "after"
            try? shot.pngRepresentation.write(to: URL(filePath: dir).appending(path: "UXF2-\(phase)-\(name).png"))
        }
    }
}
