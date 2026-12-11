import HubKit
import XCTest

/// A document action's form on FakeHub's school tab (the "Diary" tab): the header button opens the form in a sheet
/// without sending anything, the submit waits for the required field, a date-time is picked, and the submit sends the
/// form once with the action that opened it; the module's new document and toast replace the sheet. Also the
/// "Portal login" form with its autofill hints, focused on the login field (a screenshot is attached, and written to
/// `$FH_SHOTS_DIR` when the runner has it: `TEST_RUNNER_FH_SHOTS_DIR=<dir> xcodebuild test …`).
@MainActor
final class ModuleFormUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    func testADocumentActionsFormIsFilledAndSentOnce() async throws {
        let action = try await Self.documentAction("add_note")
        let (app, log) = UITestLaunch.app(["-fakeHub", "default"])
        openDiary(app)

        let button = app.buttons["docAction.add_note"]
        XCTAssertTrue(button.waitForExistence(timeout: 10), "the document's action is a header button")
        XCTAssertEqual(button.label, action.title)
        UITestLaunch.pause(1)
        shoot(app, "A1b-tab-document-actions")
        button.tap()
        XCTAssertTrue(app.navigationBars["New note"].waitForExistence(timeout: 10), "the form's own title")
        XCTAssertEqual(UITestLaunch.received(log), [], "opening a form sends nothing")

        let submit = app.buttons["form.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 5))
        XCTAssertFalse(submit.isEnabled, "the required note is empty")

        let text = app.textFields["field.text"]
        XCTAssertTrue(text.waitForExistence(timeout: 5))
        text.tap()
        text.typeText("Bring the slip")
        let when = app.buttons["field.when"]
        XCTAssertTrue(when.waitForExistence(timeout: 5), "an empty date-time offers a button")
        when.tap()
        XCTAssertTrue(app.datePickers.firstMatch.waitForExistence(timeout: 5), "then a picker")
        XCTAssertTrue(submit.isEnabled)
        submit.tap()

        XCTAssertTrue(UITestLaunch.waitFor(log, ["form:note:::add_note"]), "the form is sent once, with its opener")
        XCTAssertTrue(app.navigationBars["New note"].waitForNonExistence(timeout: 5), "the sheet closes")
        // The new note is in a section of its own at the end of the list: scroll to it.
        let row = app.cells.containing(NSPredicate(format: "label BEGINSWITH %@", "Bring the slip")).firstMatch
        for _ in 0..<6 where !row.exists { app.collectionViews.firstMatch.swipeUp(velocity: .slow) }
        XCTAssertTrue(row.waitForExistence(timeout: 5), "the module's new document has the note")
        // The fake module shows what it received: the picked time with the zone's offset.
        let words = ([row.label] + row.staticTexts.allElementsBoundByIndex.map(\.label)).joined(separator: " ")
        let offset = try NSRegularExpression(pattern: #"T\d{2}:\d{2}:00[+-]\d{2}:\d{2}"#)
        XCTAssertNotNil(offset.firstMatch(in: words, range: NSRange(words.startIndex..., in: words)),
                        "RFC 3339 with the offset: \(words)")
        UITestLaunch.pause(1)
        XCTAssertEqual(UITestLaunch.received(log), ["form:note:::add_note"], "no second send")
        XCTAssertEqual(app.state, .runningForeground)
    }

    func testTheLoginFormOffersAutoFill() async throws {
        let (app, log) = UITestLaunch.app(["-fakeHub", "default", "-fakeTabForm", "school:portal_login"])
        openDiary(app)
        XCTAssertTrue(app.navigationBars["Portal login"].waitForExistence(timeout: 10))
        let site = app.textFields["field.site"]
        XCTAssertTrue(site.waitForExistence(timeout: 5))
        XCTAssertEqual(site.value as? String, "https://school.example.org", "the module's prefill")
        let login = app.textFields["field.login"]
        login.tap()
        UITestLaunch.pause(2)
        shoot(app, "A1b-form-login-autofill")
        // With the keyboard up (and its Passwords bar) the list is short: the password is a drag away.
        let password = app.secureTextFields["field.password"]
        for _ in 0..<3 where !password.exists {
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25)))
            UITestLaunch.pause(0.5)
        }
        XCTAssertTrue(password.waitForExistence(timeout: 5), "the sealed password is a secure field")
        XCTAssertEqual(UITestLaunch.received(log), [])
    }

    // MARK: Helpers

    /// FakeHub's school tab as the app reads it: one of its document actions.
    private static func documentAction(_ id: String) async throws -> TabAction {
        let document = try await FakeHub().tab(moduleID: "school", language: "en")
        return try XCTUnwrap(document.actions.first { $0.id == id })
    }

    private func openDiary(_ app: XCUIApplication) {
        let tab = app.tabBars.buttons["Diary"]
        XCTAssertTrue(tab.waitForExistence(timeout: 15), "the Diary tab is in the bar")
        tab.tap()
    }

    private func shoot(_ app: XCUIApplication, _ name: String) {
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
