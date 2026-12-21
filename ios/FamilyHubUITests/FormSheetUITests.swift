import HubKit
import XCTest

/// The form sheets of the UX polish on FakeHub (DESIGN.md §8.9): the add-login sheet (✓ dimmed until the required
/// fields are filled, the card of fields sealed to this iPhone, help lines, ✕ that asks before losing what was typed),
/// the pairing form's scan layout (the camera, the code typed by hand, a scan that sends it by itself) and the
/// confirmation in the same sheet, then «… is connected» and the sheet closing by itself. With `FH_SHOTS_DIR` the
/// runner also saves each screen as `<name>-<appearance>-<size>.png`, in Russian, for the comparison with the
/// approved mockups (`TEST_RUNNER_FH_SHOTS_DIR=<folder>`, `TEST_RUNNER_FH_SHOTS_APPEARANCE=light|dark`,
/// `TEST_RUNNER_FH_SHOTS_SIZE=default|ax3`).
@MainActor
final class FormSheetUITests: XCTestCase {
    override func setUp() async throws {
        continueAfterFailure = false
    }

    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private var shots: String? { env["FH_SHOTS_DIR"].flatMap { $0.isEmpty ? nil : $0 } }
    private var appearance: String { env["FH_SHOTS_APPEARANCE"] ?? "dark" }
    private var size: String { env["FH_SHOTS_SIZE"] ?? "default" }

    /// The app on FakeHub; in Russian with the shot's appearance and text size when shooting, else in English.
    private func launch(_ arguments: [String]) -> XCUIApplication {
        guard shots != nil else { return UITestLaunch.app(["-fakeHub", "default", "-fakePush", "allowed"] + arguments).0 }
        let app = XCUIApplication()
        // A fresh fake hub each time: the last launch's snapshot (another test's pins) is not kept.
        var args = ["-fakeHub", "default", "-fakePush", "allowed", "-fakeFresh", "YES"] + arguments
            + ["-appearance", appearance, "-AppleLanguages", "(ru)", "-AppleLocale", "ru_RU"]
        if size == "ax3" { args += ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategoryAccessibilityXL"] }
        app.launchArguments = args
        app.launch()
        return app
    }

    private func shoot(_ app: XCUIApplication, _ name: String, pause: TimeInterval = 0.8) {
        guard let shots else { return }
        UITestLaunch.pause(pause)
        try? app.screenshot().pngRepresentation
            .write(to: URL(filePath: shots).appending(path: "\(name)-\(appearance)-\(size).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id]
    }

    /// Opens the school diary's document action `id` as its header button does (after `wait` seconds: the keys of
    /// `-fakeConfirmKeys` are made once the tabs show).
    private func open(_ app: XCUIApplication, _ id: String, wait: TimeInterval = 0) {
        let button = app.buttons["docAction.\(id)"]
        XCTAssertTrue(button.waitForExistence(timeout: 40), "the header button:\n\(app.debugDescription)")
        UITestLaunch.pause(wait)
        button.tap()
    }

    func testTheAddLoginSheetWaitsForItsRequiredFieldsAndAsksBeforeLosingThem() throws {
        let app = launch(["-fakeSavedLogins", "vault", "-fakeConfirmKeys", "YES"])
        open(app, "save_login", wait: 4)
        let site = app.textFields["field.site"]
        XCTAssertTrue(site.waitForExistence(timeout: 40), "the form is drawn:\n\(app.debugDescription)")
        let submit = element(app, "form.submit")
        XCTAssertTrue(submit.exists)
        XCTAssertFalse(submit.isEnabled, "✓ waits for the required fields")
        XCTAssertTrue(element(app, "form.sealed.footer").exists, "the card sealed to this iPhone says so")
        shoot(app, "add-login")
        guard shots == nil || size == "default" else { return }

        site.typeText("shop.example.com")
        let login = app.textFields["field.login"]
        login.tap()
        login.typeText("alice@example.com")
        let password = app.secureTextFields["field.password"]
        password.tap()
        password.typeText("hunter2")
        // The eye keeps the keyboard: the password shows as text, still focused.
        element(app, "field.password.show").tap()
        XCTAssertTrue(app.textFields["field.password"].waitForExistence(timeout: 3))
        XCTAssertTrue(app.keyboards.firstMatch.exists, "the keyboard stays up")
        XCTAssertTrue(element(app, "form.submit").isEnabled)
        shoot(app, "add-login-filled")

        // ✕ with changes asks first; «Keep editing» keeps them.
        element(app, "form.close").tap()
        XCTAssertTrue(app.staticTexts[shots == nil ? "Discard changes?" : "Отменить изменения?"].waitForExistence(timeout: 5))
        shoot(app, "add-login-discard", pause: 0.4)
        // The question is a popover over ✕: a tap outside it keeps editing.
        let outside = app.otherElements["PopoverDismissRegion"]
        if outside.exists { outside.tap() } else { try UITestLaunch.tapButton(app, shots == nil ? "Keep Editing" : "Продолжить") }
        XCTAssertTrue(app.textFields["field.site"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.textFields["field.site"].value as? String, "shop.example.com", "what was typed stays")
    }

    func testThePairingFormScansAndTurnsIntoItsConfirmationThenClosesByItself() throws {
        let app = launch(["-fakePairing", "YES", "-fakeScan", FakeHub.pairingCode, "-fakeNoAutoFaceID", "YES"])
        open(app, "pair", wait: 3)
        let viewfinder = element(app, "scan.viewfinder")
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 40), "it opens on the camera:\n\(app.debugDescription)")
        XCTAssertFalse(app.keyboards.firstMatch.exists, "no keyboard on the camera")
        XCTAssertFalse(element(app, "form.submit").exists, "no ✓: a scan sends it")
        shoot(app, "scan")

        // Typed by hand: grouped in fours, «12 of 16».
        element(app, "scan.manual").tap()
        let field = app.textFields["field.code"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.typeText(String(FakeHub.pairingCode.prefix(12)).lowercased())
        XCTAssertEqual(field.value as? String, ReceiverCode.grouped(String(FakeHub.pairingCode.prefix(12))))
        shoot(app, "scan-code")
        element(app, "scan.camera").tap()
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 5))

        // A scan sends it: the same sheet asks to connect.
        viewfinder.tap()
        let approve = app.buttons["confirm.approve"]
        XCTAssertTrue(approve.waitForExistence(timeout: 15), "the confirmation in place:\n\(app.debugDescription)")
        XCTAssertTrue(element(app, "confirm.pair.match").exists, "matches the scanned code")
        if shots == nil {
            XCTAssertTrue(app.staticTexts["Connect “\(FakeHub.pairingName)”?"].exists, "the receiver's name")
        }
        // Before Face ID: the hub's label of the module, the app's question with the receiver's name, the module's
        // own title, and what the receiver will get (SR1 C-M2).
        XCTAssertTrue(element(app, "confirm.module").exists)
        XCTAssertFalse(element(app, "confirm.module").label.contains("·"), "the module's name alone, no « · id»")
        XCTAssertTrue(element(app, "confirm.question").exists)
        XCTAssertTrue(element(app, "confirm.pair.receives").exists)
        XCTAssertTrue(app.staticTexts["Pair \(FakeHub.pairingName)?"].exists)
        XCTAssertFalse(app.buttons["confirm.banner"].exists, "no banner: it is on screen in the sheet")
        shoot(app, "confirm-inplace")
        approve.tap()
        XCTAssertTrue(element(app, "confirm.connected").waitForExistence(timeout: 10))
        shoot(app, "done", pause: 0.3)
        XCTAssertTrue(viewfinder.waitForNonExistence(timeout: 5))
        XCTAssertTrue(element(app, "confirm.connected").waitForNonExistence(timeout: 5), "the sheet closed by itself")
    }

    func testAPairingAnsweredWithoutItsIDWaitsForTheConfirmation() throws {
        guard shots == nil else { throw XCTSkip("no screenshot") }
        let app = launch(["-fakePairing", "noconfirm", "-fakeScan", FakeHub.pairingCode, "-fakeNoAutoFaceID", "YES"])
        open(app, "pair", wait: 3)
        let viewfinder = element(app, "scan.viewfinder")
        XCTAssertTrue(viewfinder.waitForExistence(timeout: 40))
        viewfinder.tap()
        XCTAssertTrue(app.buttons["confirm.approve"].waitForExistence(timeout: 15),
                      "found in the pending list and opened in the sheet:\n\(app.debugDescription)")
    }

    func testAFormsEditSheetAndTheSetupSheet() throws {
        guard shots != nil else { throw XCTSkip("screenshots only") }
        let edit = launch(["-fakePeople", "YES", "-fakeTabPage", "school:today:t1", "-fakeTabPageEdit", "YES"])
        XCTAssertTrue(element(edit, "form.submit").waitForExistence(timeout: 40))
        shoot(edit, "edit", pause: 1.5)
        edit.terminate()
        let setup = launch(["-fakeTabPins", "empty", "-servicesOpen", "school", "-servicesSheet", "setup"])
        XCTAssertTrue(element(setup, "setup.submit").waitForExistence(timeout: 40))
        shoot(setup, "setup", pause: 1.5)
    }
}
