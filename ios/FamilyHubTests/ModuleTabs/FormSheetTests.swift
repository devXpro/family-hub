import HubKit
import SwiftUI
import Testing
import UIKit
@testable import FamilyHub

/// When a module's form comes up in its sheet (`formSheet`), in a window of the test app: whole when it is read at once;
/// late, with the pressed control spinning until then, or over its still bars when its shape is known; never when the
/// person went on.
@Suite("Module forms: when the sheet rises", .serialized)
@MainActor
struct FormSheetTests {
    @Observable @MainActor final class Host: FormHost {
        var openForm: ModuleFormModel?
        var formWait: FormWait? {
            didSet { if oldValue != nil, formWait == nil { waitEnded() } }
        }
        @ObservationIgnored var waitEnded: @MainActor () -> Void = {}
        /// The screen with the control is in front.
        var isHere = true
        /// The pages on the stack over it: each draws the host's controls too (a section's own page).
        var path: [Int] = []
        @ObservationIgnored var closed: [Bool] = []
    }

    private struct Opening: View {
        @Bindable var host: Host
        var body: some View {
            if host.isHere {
                NavigationStack(path: $host.path) {
                    page.navigationDestination(for: Int.self) { _ in page }
                }
            }
        }
        private var page: some View {
            Color.clear.formSheet(host, closed: { host.closed.append($0) }, finish: { _ in host.openForm = nil })
        }
    }

    private static let opener = TabActionRequest.document("add_note")

    @MainActor
    private struct Setup {
        let host = Host()
        let fake: FakeHub
        let scripted: ScriptedHub
        let document: ModuleDocument
        let list: ModuleTabModel
        let window: UIWindow

        init() async throws {
            fake = FakeHub(scenario: .default, stepUpFresh: true)
            scripted = ScriptedHub(fake)
            let app = await TestApp.make([fake], scripted: [scripted])
            let hub = try #require(app.model.active)
            await app.settle(scripted)
            document = hub.document(of: "school")
            list = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model)
            let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
            window = UIWindow(windowScene: scene)
            window.rootViewController = UIHostingController(rootView: Opening(host: host).environment(hub)
                .environment(app.model))
            window.isHidden = false
            window.layoutIfNeeded()
        }

        var isUp: Bool { window.rootViewController?.presentedViewController != nil }

        /// A tap on «Add a note».
        func tap() -> ModuleFormModel { tap("note", title: "Add a note", opener: FormSheetTests.opener) }

        func tap(_ id: String, title: String, opener: TabActionRequest) -> ModuleFormModel {
            let form = list.makeForm(id, title: title, opener: opener)
            host.openForm = form
            return form
        }

        /// The sheet's text inputs: a `UITextField`, or the `UITextView` of a field of several lines.
        var inputs: [UIView] {
            func under(_ view: UIView) -> [UIView] {
                view is UITextField || view is UITextView ? [view] : view.subviews.flatMap(under)
            }
            return window.rootViewController?.presentedViewController.map { under($0.view) } ?? []
        }

        func input(showing text: String) -> UIView? { inputs.first { Self.text($0) == text } }

        static func text(_ input: UIView) -> String? { (input as? UITextField)?.text ?? (input as? UITextView)?.text }
    }

    @Test func aFormReadAtOnceRisesWholeAndSaysWhetherItWasSent() async throws {
        let s = try await Setup()
        let cancelled = s.tap()
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(cancelled.form != nil, "read before the sheet rose")
        try #require(await eventually(.seconds(3)) { s.host.formWait == nil })
        s.host.openForm = nil
        try #require(await eventually(.seconds(3)) { s.host.closed == [false] }, "nothing was sent: nobody reads again")

        let sent = s.tap()
        try #require(await eventually(.seconds(3)) { s.isUp })
        _ = await sent.take(TabActionResult(toast: "Added"))
        s.host.openForm = nil
        try #require(await eventually(.seconds(3)) { s.host.closed == [false, true] })
    }

    @Test func aFormOfAnUnknownShapeWaitsOnItsControlAndOpensWhole() async throws {
        let s = try await Setup()
        var wasUp: [Bool] = []
        s.host.waitEnded = { wasUp.append(s.isUp) }
        await s.scripted.hold("form")
        let form = s.tap()
        try #require(await eventually(.seconds(3)) { s.host.spins(Self.opener) })
        try await Task.sleep(for: .milliseconds(400))
        #expect(!s.isUp && form.form == nil, "the screen stays")
        await s.scripted.release("form")
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(form.form != nil)
        try #require(await eventually(.seconds(3)) { s.host.formWait == nil })
        #expect(wasUp == [true], "the control spins until the sheet is there, not only until the form is read")
        try #require(await eventually(.seconds(3)) { s.document.formShapes["note"] != nil }, "the next time it is known")
    }

    @Test func aFormThatCannotBeReadRisesWithTheReason() async throws {
        let s = try await Setup()
        await s.scripted.hold("form")
        await s.scripted.fail("form", with: HubError(code: .upstream, status: 502, message: "down", module: "school"))
        let form = s.tap()
        try #require(await eventually(.seconds(3)) { s.host.spins(Self.opener) })
        await s.scripted.release("form")
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(form.form == nil && form.loadError != nil)
        try #require(await eventually(.seconds(3)) { s.host.formWait == nil }, "nothing spins behind the reason")
    }

    @Test func aFormOfAKnownShapeRisesOverItsBarsAfterAMoment() async throws {
        let s = try await Setup()
        s.document.formShapes["note"] = .any
        await s.scripted.hold("form")
        let tapped = ContinuousClock.now
        let form = s.tap()
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(tapped.duration(to: .now) >= ScreenTiming.pushHold, "it waits a moment first")
        #expect(form.form == nil && !s.host.spins(Self.opener), "the bars stand for it")
        await s.scripted.release("form")
        try #require(await eventually(.seconds(3)) { form.form != nil })
    }

    @Test func nothingRisesOverAScreenThePersonWentTo() async throws {
        let s = try await Setup()
        await s.scripted.hold("form")
        let form = s.tap()
        try #require(await eventually(.seconds(3)) { s.host.spins(Self.opener) })
        s.host.isHere = false
        try #require(await eventually(.seconds(3)) { s.host.openForm == nil && s.host.formWait == nil })
        #expect(form.isClosed, "no Face ID of its saved values either")
        await s.scripted.release("form")
        try await Task.sleep(for: .milliseconds(300))
        s.host.isHere = true
        try await Task.sleep(for: .milliseconds(300))
        #expect(!s.isUp)
    }

    @Test func aFormTappedOnAPageOverTheListRisesOnceOverThatPage() async throws {
        let s = try await Setup()
        s.host.path = [1]
        try await Task.sleep(for: .milliseconds(800))
        let form = s.tap()
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(form.form != nil)
        s.host.openForm = nil
        try #require(await eventually(.seconds(3)) { s.host.closed == [false] }, "one sheet, one end")
        // And one that is left with the page. (Its shape is known by now, and it would rise over its bars.)
        s.document.formShapes = [:]
        await s.scripted.hold("form")
        _ = s.tap()
        try #require(await eventually(.seconds(3)) { s.host.spins(Self.opener) })
        s.host.path = []
        try #require(await eventually(.seconds(3)) { s.host.openForm == nil })
        await s.scripted.release("form")
        try await Task.sleep(for: .milliseconds(800))
        #expect(!s.isUp)
    }

    @Test func aSecondTapOpensNoSecondSheetAndAnotherControlTakesTheWaitOver() async throws {
        let s = try await Setup()
        await s.scripted.hold("form")
        let first = s.tap()
        try #require(await eventually(.seconds(3)) { s.host.spins(Self.opener) })
        #expect(!s.host.takesTap(Self.opener) && s.host.openForm?.id == first.id, "the same control: it waits already")
        #expect(s.host.takesTap(.document("portal_login")))
        #expect(s.host.openForm == nil && s.host.formWait == nil && first.isClosed)
        let second = s.tap()
        await s.scripted.release("form")
        try #require(await eventually(.seconds(3)) { s.isUp })
        #expect(s.host.openForm?.id == second.id)
    }

    /// How the field is drawn that a later read makes a receiver's code.
    enum Drawn: CaseIterable { case scanLayout, row, header }

    /// An input holds its text, its undo history and, in the scan layout, a copy of the text in the view: none of it may
    /// bring the hub's text back into a field that became `pins: receiver`.
    @Test(arguments: Drawn.allCases)
    func aFieldThatBecomesPinsIsANewInput(drawn: Drawn) async throws {
        let s = try await Setup()
        let hubsText = FakeHub.strangerCode
        await s.fake.offerPairing()
        func serve(pins: Bool) async {
            await s.fake.servePairingCode(value: hubsText, pins: pins)
            let label = LocalizedText(["en": "Name"])
            switch drawn {
            case .scanLayout: break
            case .row: await s.fake.addFormField(FormField(key: "name", label: label, type: .text), module: "school",
                                                 form: "pair")
            case .header:
                await s.fake.addFormField(FormField(key: "code", label: label, type: .emoji), module: "school",
                                          form: "pair")
                await s.fake.addFormField(FormField(key: "title", label: label, type: .text, value: hubsText,
                                                    pins: pins ? FormFieldPins.receiver : nil),
                                          module: "school", form: "pair")
            }
        }
        await serve(pins: false)
        let form = s.tap("pair", title: "Pair a Mac", opener: .document("pair"))
        #expect(await eventually(.seconds(5)) { s.input(showing: hubsText) != nil }, "a plain field shows its prefill")
        let old = try #require(s.input(showing: hubsText))

        await serve(pins: true)
        await s.scripted.fail("submitForm", with: HubError(code: .invalid, status: 400, message: "invalid"))
        guard case .stays = await form.submit() else { Issue.record("the form stays"); return }
        let key = try #require(form.form?.pinsField?.key)
        #expect(await eventually(.seconds(3)) { s.input(showing: hubsText) == nil }, "the input is empty")
        #expect(await eventually(.seconds(3)) { old.window == nil }, "a new input, without the old one's undo history")
        for input in s.inputs where input.undoManager?.canUndo == true { input.undoManager?.undo() }
        try await Task.sleep(for: .milliseconds(200))
        #expect(form.values[key] == "" && s.input(showing: hubsText) == nil)
        s.host.openForm = nil
        try #require(await eventually(.seconds(3)) { s.host.closed == [false] })
    }
}
