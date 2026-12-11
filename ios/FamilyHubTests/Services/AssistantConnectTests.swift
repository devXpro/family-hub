import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// C4: the assistants' links, the copy and the in-app browser, and the browser-key step on a hub that is not built
/// into the app.
@Suite("Services: connecting an assistant")
@MainActor
struct AssistantConnectTests {
    /// An in-app browser that records what it was asked to open and closes at once.
    @MainActor final class RecordingBrowser: InAppBrowser {
        private(set) var opened: [URL] = []
        /// What the person does in the browser before closing it.
        var onOpen: (() async -> Void)?
        func open(_ url: URL) async {
            opened.append(url)
            await onOpen?()
        }
    }

    /// An opener that records what it was asked to open.
    @MainActor final class RecordingOpener: URLOpener {
        private(set) var opened: [URL] = []
        func open(_ url: URL) async { opened.append(url) }
    }

    @MainActor final class RefreshCounter {
        var count = 0
    }

    private func makeConnector(_ origin: HubOrigin, appKeyOnly: Bool = false)
        async throws -> (TestApp, AssistantConnector, RecordingBrowser, FakeHub, CopyBox) {
        let (app, connector, browser, fake, copied, _, _) = try await makeFull(origin, appKeyOnly: appKeyOnly)
        return (app, connector, browser, fake, copied)
    }

    private func makeFull(_ origin: HubOrigin, appKeyOnly: Bool = false)
        async throws -> (TestApp, AssistantConnector, RecordingBrowser, FakeHub, CopyBox, RecordingOpener, RefreshCounter) {
        let fake = FakeHub(stepUpFresh: true, origin: origin)
        if appKeyOnly {
            // Alice keeps only the app's own key.
            try await fake.deletePasskey(id: "pk_iphone")
            try await fake.deletePasskey(id: "pk_mac")
        }
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        let browser = RecordingBrowser()
        let copied = CopyBox()
        let opener = RecordingOpener()
        let refreshes = RefreshCounter()
        let connector = AssistantConnector(hub: hub, app: app.model, browser: browser, opener: opener,
                                           refresh: { refreshes.count += 1 }) { copied.values.append($0) }
        return (app, connector, browser, fake, copied, opener, refreshes)
    }

    @MainActor final class CopyBox {
        var values: [String] = []
    }

    private let card = ServiceCard(
        module: AccountModule(id: "school", name: "Школьный дневник", description: "", enabled: true, configured: true,
                              healthy: true, mcpURL: "https://hub.example.org/mcp/school"),
        leaving: nil)

    // MARK: Links

    @Test func encodingIsJavaScriptsEncodeURIComponent() {
        #expect(AssistantLinks.encodeURIComponent("https://hub.example.org/mcp/school?x=1&y=2")
            == "https%3A%2F%2Fhub.example.org%2Fmcp%2Fschool%3Fx%3D1%26y%3D2")
        #expect(AssistantLinks.encodeURIComponent("a b!*'()~-_.") == "a%20b!*'()~-_.")
        #expect(AssistantLinks.encodeURIComponent("Дневник") == "%D0%94%D0%BD%D0%B5%D0%B2%D0%BD%D0%B8%D0%BA")
    }

    @Test func claudesLinkFillsInTheNameAndTheAddress() {
        let url = AssistantLinks.claude(name: "School diary", mcpURL: "https://hub.example.org/mcp/school")
        #expect(url?.absoluteString == "https://claude.ai/customize/connectors?modal=add-custom-connector"
            + "&connectorName=School%20diary&connectorUrl=https%3A%2F%2Fhub.example.org%2Fmcp%2Fschool")
        #expect(AssistantConnector.url(.chatGPT, for: card)?.absoluteString == "https://chatgpt.com/plugins")
    }

    // MARK: The browser-key step's rule

    @Test func theStepAppliesOnlyToAnAppKeyHubWithoutABrowserKey() {
        let appKey = Passkey(id: "pk_app", name: "Family Hub AI", createdAt: Date(), app: "Family Hub AI")
        let browserKey = Passkey(id: "pk_mac", name: "Mac", createdAt: Date())
        #expect(BrowserKeyStep.applies(deviceLinks: true, passkeys: [appKey]))
        #expect(!BrowserKeyStep.applies(deviceLinks: true, passkeys: [appKey, browserKey]))
        #expect(!BrowserKeyStep.applies(deviceLinks: false, passkeys: [appKey]))
    }

    // MARK: Connecting

    @Test func chatGPTCopiesTheAddressSaysSoAndOpensItsPage() async throws {
        let (app, connector, browser, _, copied) = try await makeConnector(TestOrigins.main)
        await connector.connect(.chatGPT, card: card)
        #expect(copied.values == ["https://hub.example.org/mcp/school"])
        #expect(app.model.toast?.text == "Address copied — paste it into ChatGPT")
        #expect(browser.opened.map(\.absoluteString) == ["https://chatgpt.com/plugins"])
        #expect(connector.pending == nil)
    }

    @Test func claudeCopiesSilently() async throws {
        let (app, connector, browser, _, copied) = try await makeConnector(TestOrigins.main)
        await connector.connect(.claude, card: card)
        #expect(copied.values == ["https://hub.example.org/mcp/school"])
        #expect(app.model.toast == nil)
        #expect(browser.opened.isEmpty)
    }

    @Test func claudeGoesToTheSystemOpenerNotTheBrowser() async throws {
        let (_, connector, browser, _, _, opener, _) = try await makeFull(TestOrigins.main)
        await connector.connect(.claude, card: card)
        #expect(opener.opened == [AssistantLinks.claude(name: card.name, mcpURL: card.mcpURL)])
        #expect(opener.opened.first?.host() == "claude.ai")
        #expect(browser.opened.isEmpty)
    }

    @Test func chatGPTNeverUsesTheSystemOpener() async throws {
        let (_, connector, browser, _, _, opener, _) = try await makeFull(TestOrigins.main)
        await connector.connect(.chatGPT, card: card)
        #expect(browser.opened.map(\.absoluteString) == ["https://chatgpt.com/plugins"])
        #expect(opener.opened.isEmpty)
    }

    @Test func returningFromClaudeRefreshesOnce() async throws {
        let (_, connector, _, _, _, _, refreshes) = try await makeFull(TestOrigins.main)
        await connector.becameActive()
        #expect(refreshes.count == 0)
        await connector.connect(.claude, card: card)
        await connector.becameActive()
        await connector.becameActive()
        #expect(refreshes.count == 1)
    }

    @Test func comingBackFromAnAssistantIsCountedForTheConnectSection() async throws {
        let (_, connector, _, _, _, _, _) = try await makeFull(TestOrigins.main)
        #expect(connector.returns == 0)
        await connector.becameActive()
        #expect(connector.returns == 0, "the app became active without an assistant's page opened")
        await connector.connect(.claude, card: card)
        await connector.becameActive()
        #expect(connector.returns == 1)
        await connector.connect(.chatGPT, card: card)
        #expect(connector.returns == 2, "the in-app browser closed")
    }

    @Test func returningAfterChatGPTDoesNotRefresh() async throws {
        let (_, connector, _, _, _, _, refreshes) = try await makeFull(TestOrigins.main)
        await connector.connect(.chatGPT, card: card)
        await connector.becameActive()
        #expect(refreshes.count == 0)
    }

    @Test func anAppKeyHubWithABrowserKeyGoesStraightOn() async throws {
        let (_, connector, browser, _, _, opener, _) = try await makeFull(TestOrigins.other)
        await connector.connect(.claude, card: card)
        #expect(connector.pending == nil)
        #expect(browser.opened.isEmpty)
        #expect(opener.opened.count == 1)
    }

    @Test func anAppKeyOnlyPersonIsOfferedTheBrowserKeyFirst() async throws {
        let (_, connector, browser, fake, _, opener, _) = try await makeFull(TestOrigins.other, appKeyOnly: true)
        await connector.connect(.claude, card: card)
        #expect(connector.pending?.assistant == .claude)
        #expect(browser.opened.isEmpty)
        #expect(opener.opened.isEmpty)
        // The person closes the browser without saving a key: the link is withdrawn, the assistant does not open.
        await connector.addBrowserKey()
        #expect(browser.opened.count == 1)
        #expect(browser.opened.first?.absoluteString.hasPrefix("https://family.example.com/join#t=") == true)
        #expect(connector.pending == nil)
        #expect(opener.opened.isEmpty)
        #expect(!connector.handedOff)
        #expect(try await fake.deviceLinks().isEmpty)
    }

    @Test func theBrowserKeyStepComesFirstThenClaudeOpensInTheApp() async throws {
        let (_, connector, browser, fake, _, opener, _) = try await makeFull(TestOrigins.other, appKeyOnly: true)
        // In the browser the person saves a passkey from the device link.
        browser.onOpen = { _ = try? await fake.passkeyFinish(credential: Data(), name: "Passwords") }
        await connector.connect(.claude, card: card)
        #expect(connector.pending?.assistant == .claude)
        #expect(opener.opened.isEmpty)
        await connector.addBrowserKey()
        #expect(browser.opened.count == 1)
        #expect(browser.opened.first?.absoluteString.hasPrefix("https://family.example.com/join#t=") == true)
        #expect(opener.opened == [AssistantLinks.claude(name: card.name, mcpURL: card.mcpURL)])
        #expect(connector.handedOff)
        #expect(connector.pending == nil)
    }

    @Test func aCancelledStepUpKeepsTheBrowserKeyStepOpen() async throws {
        let (app, connector, browser, fake, _) = try await makeConnector(TestOrigins.other, appKeyOnly: true)
        await connector.connect(.chatGPT, card: card)
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await connector.addBrowserKey()
        #expect(connector.pending != nil)
        #expect(connector.error == nil)
        #expect(browser.opened.isEmpty)
    }
}
