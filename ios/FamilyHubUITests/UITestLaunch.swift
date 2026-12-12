import Foundation
import XCTest

/// Launching the app on FakeHub in English, and the fake hub's record of tab actions (`-fakeTabLog`).
@MainActor
enum UITestLaunch {
    /// The app's Cancel in English (`common.cancel`).
    static let cancel = "Cancel"

    /// Launches the app in English with these arguments, its tab actions logged to a new file.
    static func app(_ arguments: [String]) -> (XCUIApplication, URL) {
        let log = FileManager.default.temporaryDirectory.appending(path: "tab-actions-\(UUID().uuidString).log")
        let app = XCUIApplication()
        app.launchArguments = arguments + ["-fakeTabLog", log.path, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        return (app, log)
    }

    /// The tab actions the fake hub received, `section:row:action` each.
    static func received(_ log: URL) -> [String] {
        let text = (try? String(contentsOf: log, encoding: .utf8)) ?? ""
        return text.split(separator: "\n").map(String.init)
    }

    /// The values of the forms the fake hub received, `<form>:key=value;key=value` each (`-fakeTabLog`'s `.values`).
    static func receivedValues(_ log: URL) -> [String] {
        let text = (try? String(contentsOf: URL(filePath: log.path + ".values"), encoding: .utf8)) ?? ""
        return text.split(separator: "\n").map(String.init)
    }

    /// Waits until the fake hub's record is exactly this.
    static func waitFor(_ log: URL, _ expected: [String], timeout: TimeInterval = 5) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if received(log) == expected { return true }
            pause(0.1)
        }
        return received(log) == expected
    }

    /// Lets the app run for a while (animations, a popover that would close by itself).
    static func pause(_ seconds: TimeInterval) {
        RunLoop.current.run(until: Date().addingTimeInterval(seconds))
    }

    /// Taps the hittable button with this label (the newest one when a swipe's button and a dialog's share it).
    static func tapButton(_ app: XCUIApplication, _ label: String, timeout: TimeInterval = 5) throws {
        let buttons = app.buttons.matching(NSPredicate(format: "label == %@", label))
        XCTAssertTrue(buttons.firstMatch.waitForExistence(timeout: timeout), "a button \(label) shows")
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if let button = buttons.allElementsBoundByIndex.last(where: { $0.exists && $0.isHittable }) {
                button.tap()
                return
            }
            pause(0.2)
        }
        XCTFail("no hittable button \(label):\n\(app.debugDescription)")
    }
}
