import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// C4: the assistants' links, ChatGPT's sheet, Claude's hand-off, and the browser-key step (in the system's sign-in
/// sheet, through a fake) on a hub that is not built into the app. The app has no embedded browser: ChatGPT never
/// opens a link.
@Suite("Services: connecting an assistant")
@MainActor
struct AssistantConnectTests {
    /// An opener that records what it was asked to open.
    @MainActor final class RecordingOpener: URLOpener {
        private(set) var opened: [URL] = []
        func open(_ url: URL) async { opened.append(url) }
    }

    @MainActor final class RefreshCounter {
        var count = 0
    }

    @MainActor final class CopyBox {
        var values: [String] = []
    }

    /// One connector on a fake hub, with everything it touches recorded.
    struct Rig {
        let app: TestApp
        let connector: AssistantConnector
        let sheet: FakeWebSheet
        let fake: FakeHub
        let copied: CopyBox
        let opener: RecordingOpener
        let refreshes: RefreshCounter
    }

    /// - Parameters:
    ///   - appKeyOnly: Alice keeps only the app's own key, so the browser-key step applies.
    ///   - behavior: what the hub's /join page does in the sheet.
    private func makeRig(_ origin: HubOrigin, appKeyOnly: Bool = false,
                         behavior: FakeWebSheet.Behavior = .savesPasskey, sheetHubs: [FakeHub]? = nil) async throws -> Rig {
        let fake = FakeHub(stepUpFresh: true, origin: origin)
        if appKeyOnly {
            try await fake.deletePasskey(id: "pk_iphone")
            try await fake.deletePasskey(id: "pk_mac")
        }
        let sheet = FakeWebSheet(hubs: sheetHubs ?? [fake], behavior: behavior)
        let app = await TestApp.make([fake], webSheet: sheet)
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        let copied = CopyBox()
        let opener = RecordingOpener()
        let refreshes = RefreshCounter()
        let connector = AssistantConnector(hub: hub, app: app.model, opener: opener,
                                           refresh: { refreshes.count += 1 }) { copied.values.append($0) }
        return Rig(app: app, connector: connector, sheet: sheet, fake: fake, copied: copied, opener: opener,
                   refreshes: refreshes)
    }

    private let card = ServiceCard(
        module: AccountModule(id: "school", name: "School diary", description: "", enabled: true, configured: true,
                              healthy: true, mcpURL: "https://hub.example.org/mcp/school"),
        leaving: nil)

    // MARK: Links

    @Test func encodingIsJavaScriptsEncodeURIComponent() {
        #expect(AssistantLinks.encodeURIComponent("https://hub.example.org/mcp/school?x=1&y=2")
            == "https%3A%2F%2Fhub.example.org%2Fmcp%2Fschool%3Fx%3D1%26y%3D2")
        #expect(AssistantLinks.encodeURIComponent("a b!*'()~-_.") == "a%20b!*'()~-_.")
        #expect(AssistantLinks.encodeURIComponent("Diary é") == "Diary%20%C3%A9")
    }

    @Test func claudesLinkFillsInTheNameAndTheAddress() {
        let url = AssistantLinks.claude(name: "School diary", mcpURL: "https://hub.example.org/mcp/school")
        #expect(url?.absoluteString == "https://claude.ai/customize/connectors?modal=add-custom-connector"
            + "&connectorName=School%20diary&connectorUrl=https%3A%2F%2Fhub.example.org%2Fmcp%2Fschool")
        #expect(AssistantConnector.claudeURL(for: card) == url)
    }

    @Test func claudesConnectorIsNamedByTheManifestNotByTheTab() {
        let browser = ServiceCard(
            module: AccountModule(id: "browser", name: "Browser", description: "", enabled: true, configured: true,
                                  healthy: true, mcpURL: "https://hub.example.org/mcp/browser",
                                  tab: ModuleTab(title: ["en": "Web browser", "ru": "Браузер"], icon: "globe")),
            leaving: nil)
        #expect(browser.name != "Browser", "the card shows the tab's name")
        #expect(AssistantConnector.claudeURL(for: browser)?.absoluteString
            == "https://claude.ai/customize/connectors?modal=add-custom-connector"
            + "&connectorName=Browser&connectorUrl=https%3A%2F%2Fhub.example.org%2Fmcp%2Fbrowser")
    }

    // MARK: The browser-key step's rule

    @Test func theStepAppliesOnlyToAnAppKeyHubWithoutABrowserKey() {
        let appKey = Passkey(id: "pk_app", name: "Family Hub AI", createdAt: Date(), app: "Family Hub AI")
        let browserKey = Passkey(id: "pk_mac", name: "Mac", createdAt: Date())
        #expect(BrowserKeyStep.applies(deviceLinks: true, passkeys: [appKey]))
        #expect(!BrowserKeyStep.applies(deviceLinks: true, passkeys: [appKey, browserKey]))
        #expect(!BrowserKeyStep.applies(deviceLinks: false, passkeys: [appKey]))
    }

    // MARK: ChatGPT's sheet

    @Test func chatGPTShowsItsSheetWithTheAddressAndOpensNothing() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.chatGPT, card: card)
        #expect(rig.connector.chatGPTSheet?.address == "https://hub.example.org/mcp/school")
        #expect(rig.connector.pending == nil)
        // No link of any kind, no browser sheet, and the tap itself copies nothing and shows no toast.
        #expect(rig.opener.opened.isEmpty)
        #expect(rig.sheet.opened.isEmpty)
        #expect(rig.copied.values.isEmpty)
        #expect(rig.app.model.toast == nil)
        #expect(!rig.connector.handedOff)
    }

    @Test func theSheetsCopyButtonCopiesTheAddressAndConfirms() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.chatGPT, card: card)
        let sheet = try #require(rig.connector.chatGPTSheet)
        #expect(!sheet.copied && sheet.copies == 0)
        sheet.copyAddress()
        #expect(rig.copied.values == ["https://hub.example.org/mcp/school"])
        #expect(sheet.copied && sheet.copies == 1)
        sheet.resetCopied()
        #expect(!sheet.copied)
        sheet.copyAddress()
        #expect(rig.copied.values.count == 2 && sheet.copies == 2)
    }

    @Test func shareSendsTheAddressAsPlainText() {
        let sheet = ChatGPTSheetModel(address: "https://hub.example.org/mcp/school", copy: { _ in })
        #expect(sheet.shareText == "https://hub.example.org/mcp/school")
    }

    @Test func closingTheSheetOpensTheConnectSectionAndReadsTheConnections() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.chatGPT, card: card)
        #expect(rig.connector.returns == 0 && rig.refreshes.count == 0)
        await rig.connector.chatGPTSheetClosed()
        #expect(rig.connector.chatGPTSheet == nil)
        #expect(rig.connector.returns == 1)
        #expect(rig.refreshes.count == 1)
        // The person adds the connector on a computer and comes back: read once more, then not again.
        await rig.connector.becameActive()
        await rig.connector.becameActive()
        #expect(rig.refreshes.count == 2)
        #expect(rig.connector.returns == 2)
    }

    @Test func chatGPTNeverUsesTheSystemOpener() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.chatGPT, card: card)
        await rig.connector.chatGPTSheetClosed()
        await rig.connector.connect(.chatGPT, card: card)
        #expect(rig.opener.opened.isEmpty)
        #expect(rig.sheet.opened.isEmpty)
    }

    // MARK: Claude

    @Test func claudeCopiesSilently() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.claude, card: card)
        #expect(rig.copied.values == ["https://hub.example.org/mcp/school"])
        #expect(rig.app.model.toast == nil)
        #expect(rig.connector.chatGPTSheet == nil)
    }

    @Test func claudeGoesToTheSystemOpener() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.connect(.claude, card: card)
        #expect(rig.opener.opened == [AssistantLinks.claude(name: card.name, mcpURL: card.mcpURL)])
        #expect(rig.opener.opened.first?.host() == "claude.ai")
        #expect(rig.sheet.opened.isEmpty)
        #expect(rig.connector.chatGPTSheet == nil)
    }

    @Test func returningFromClaudeRefreshesOnce() async throws {
        let rig = try await makeRig(TestOrigins.main)
        await rig.connector.becameActive()
        #expect(rig.refreshes.count == 0)
        await rig.connector.connect(.claude, card: card)
        await rig.connector.becameActive()
        await rig.connector.becameActive()
        #expect(rig.refreshes.count == 1)
    }

    @Test func comingBackFromAnAssistantIsCountedForTheConnectSection() async throws {
        let rig = try await makeRig(TestOrigins.main)
        #expect(rig.connector.returns == 0)
        await rig.connector.becameActive()
        #expect(rig.connector.returns == 0, "the app became active without an assistant's page out")
        await rig.connector.connect(.claude, card: card)
        await rig.connector.becameActive()
        #expect(rig.connector.returns == 1)
        await rig.connector.connect(.chatGPT, card: card)
        await rig.connector.chatGPTSheetClosed()
        #expect(rig.connector.returns == 2, "ChatGPT's sheet closed")
    }

    // MARK: The browser-key step

    @Test func anAppKeyHubWithABrowserKeyGoesStraightOn() async throws {
        let rig = try await makeRig(TestOrigins.other)
        await rig.connector.connect(.claude, card: card)
        #expect(rig.connector.pending == nil)
        #expect(rig.sheet.opened.isEmpty)
        #expect(rig.opener.opened.count == 1)
        await rig.connector.connect(.chatGPT, card: card)
        #expect(rig.connector.pending == nil && rig.connector.chatGPTSheet != nil)
    }

    @Test func anAppKeyOnlyPersonIsOfferedTheBrowserKeyBeforeChatGPTsSheet() async throws {
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true)
        await rig.connector.connect(.chatGPT, card: card)
        #expect(rig.connector.pending?.assistant == .chatGPT)
        #expect(rig.connector.chatGPTSheet == nil, "the key sheet comes first")
        #expect(rig.sheet.opened.isEmpty)
        #expect(rig.opener.opened.isEmpty)
    }

    @Test func theKeyIsSavedInTheSystemSheetThenChatGPTsSheetShows() async throws {
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true)
        await rig.connector.connect(.chatGPT, card: card)
        await rig.connector.addBrowserKey()
        // The device link opened in the system's sign-in sheet (the app's own scheme as its callback), nothing else.
        #expect(rig.sheet.opened.count == 1)
        #expect(rig.sheet.opened.first?.absoluteString.hasPrefix("https://family.example.com/join#t=") == true)
        #expect(rig.connector.pending == nil)
        #expect(rig.connector.chatGPTSheet?.address == "https://hub.example.org/mcp/school")
        #expect(rig.opener.opened.isEmpty, "ChatGPT never opens a link")
        #expect(try await rig.fake.passkeys().contains { $0.app == nil })
    }

    @Test func theKeyStepComesFirstThenClaudeOpensInTheApp() async throws {
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true)
        await rig.connector.connect(.claude, card: card)
        #expect(rig.connector.pending?.assistant == .claude)
        #expect(rig.opener.opened.isEmpty)
        await rig.connector.addBrowserKey()
        #expect(rig.sheet.opened.count == 1)
        #expect(rig.opener.opened == [AssistantLinks.claude(name: card.name, mcpURL: card.mcpURL)])
        #expect(rig.connector.handedOff)
        #expect(rig.connector.pending == nil)
        #expect(rig.connector.chatGPTSheet == nil)
    }

    @Test func cancellingTheSheetWithoutAKeyWithdrawsTheLinkAndOpensNothing() async throws {
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true, behavior: .close)
        await rig.connector.connect(.chatGPT, card: card)
        await rig.connector.addBrowserKey()
        #expect(rig.sheet.opened.count == 1)
        #expect(rig.connector.pending == nil)
        #expect(rig.connector.chatGPTSheet == nil)
        #expect(rig.connector.error == nil, "Cancel is the person's own choice")
        #expect(rig.opener.opened.isEmpty)
        #expect(try await rig.fake.deviceLinks().isEmpty, "the unused link is withdrawn")
    }

    @Test func openInTheAppWithoutAKeyIsTheSameAsCancel() async throws {
        let back = try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Ffamily.example.com&kind=connect"))
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true, behavior: .answer(back))
        await rig.connector.connect(.claude, card: card)
        await rig.connector.addBrowserKey()
        #expect(rig.connector.pending == nil && rig.connector.error == nil)
        #expect(rig.opener.opened.isEmpty)
        #expect(try await rig.fake.deviceLinks().isEmpty)
    }

    @Test func aSheetThatCannotShowIsAnErrorAndWithdrawsTheLink() async throws {
        // No hub answers in the sheet: it could not be shown.
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true, behavior: .cancel, sheetHubs: [])
        await rig.connector.connect(.chatGPT, card: card)
        await rig.connector.addBrowserKey()
        #expect(rig.connector.error as? WebSheetError == .unavailable)
        #expect(rig.connector.pending == nil && rig.connector.chatGPTSheet == nil)
        #expect(try await rig.fake.deviceLinks().isEmpty)
    }

    @Test func aCancelledStepUpKeepsTheBrowserKeyStepOpen() async throws {
        let rig = try await makeRig(TestOrigins.other, appKeyOnly: true)
        await rig.connector.connect(.chatGPT, card: card)
        await rig.fake.expireStepUp()
        rig.app.ceremony.failure = .cancelled
        await rig.connector.addBrowserKey()
        #expect(rig.connector.pending != nil)
        #expect(rig.connector.error == nil)
        #expect(rig.sheet.opened.isEmpty)
    }

    // MARK: The demo

    @Test func inTheDemoChatGPTsSheetShowsWithTheDemosAddressAndClaudeIsExplained() async throws {
        let app = await TestApp.make([], seeded: false)
        await app.model.enterDemo()
        let demo = try #require(app.model.demo)
        let hub = try #require(demo.active)
        let opener = RecordingOpener()
        let copied = CopyBox()
        let connector = AssistantConnector(hub: hub, app: demo, opener: opener, copy: { copied.values.append($0) })
        let sample = ServiceCard(
            module: AccountModule(id: "school", name: "School Diary", description: "", enabled: true, configured: true,
                                  healthy: true, mcpURL: "https://demo.example.com/mcp/school"),
            leaving: nil)

        await connector.connect(.chatGPT, card: sample)
        #expect(connector.chatGPTSheet?.address == "https://demo.example.com/mcp/school")
        #expect(connector.pending == nil && opener.opened.isEmpty)
        #expect(demo.toast == nil, "ChatGPT's sheet is the answer: no capsule")

        connector.chatGPTSheet = nil
        await connector.connect(.claude, card: sample)
        #expect(connector.chatGPTSheet == nil)
        #expect(opener.opened.isEmpty && copied.values.isEmpty, "nothing leaves the device")
        #expect(demo.toast?.symbol == "info.circle.fill", "Claude keeps the demo's sentence")
    }
}
