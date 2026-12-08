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
        func open(_ url: URL) async { opened.append(url) }
    }

    private func makeConnector(_ origin: HubOrigin, appKeyOnly: Bool = false)
        async throws -> (TestApp, AssistantConnector, RecordingBrowser, FakeHub, CopyBox) {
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
        let connector = AssistantConnector(hub: hub, app: app.model, browser: browser) { copied.values.append($0) }
        return (app, connector, browser, fake, copied)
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
        let builtIn = SignInPath(origin: TestOrigins.builtIn, rpID: "hub.example.org", builtInDomains: ["hub.example.org"])
        #expect(BrowserKeyStep.applies(path: .appAuthenticator, deviceLinks: true, passkeys: [appKey]))
        #expect(!BrowserKeyStep.applies(path: .appAuthenticator, deviceLinks: true, passkeys: [appKey, browserKey]))
        #expect(!BrowserKeyStep.applies(path: .appAuthenticator, deviceLinks: false, passkeys: [appKey]))
        #expect(!BrowserKeyStep.applies(path: builtIn, deviceLinks: true, passkeys: [appKey]))
    }

    // MARK: Connecting

    @Test func chatGPTCopiesTheAddressSaysSoAndOpensItsPage() async throws {
        let (app, connector, browser, _, copied) = try await makeConnector(TestOrigins.builtIn)
        await connector.connect(.chatGPT, card: card)
        #expect(copied.values == ["https://hub.example.org/mcp/school"])
        #expect(app.model.toast?.text == "Address copied — paste it into ChatGPT")
        #expect(browser.opened.map(\.absoluteString) == ["https://chatgpt.com/plugins"])
        #expect(connector.pending == nil)
    }

    @Test func claudeCopiesSilently() async throws {
        let (app, connector, browser, _, copied) = try await makeConnector(TestOrigins.builtIn)
        await connector.connect(.claude, card: card)
        #expect(copied.values == ["https://hub.example.org/mcp/school"])
        #expect(app.model.toast == nil)
        #expect(browser.opened.first?.host() == "claude.ai")
    }

    @Test func anAppKeyHubWithABrowserKeyGoesStraightOn() async throws {
        let (_, connector, browser, _, _) = try await makeConnector(TestOrigins.other)
        await connector.connect(.claude, card: card)
        #expect(connector.pending == nil)
        #expect(browser.opened.count == 1)
    }

    @Test func anAppKeyOnlyPersonIsOfferedTheBrowserKeyFirst() async throws {
        let (_, connector, browser, fake, _) = try await makeConnector(TestOrigins.other, appKeyOnly: true)
        await connector.connect(.claude, card: card)
        #expect(connector.pending?.assistant == .claude)
        #expect(browser.opened.isEmpty)
        // The person closes the browser without saving a key: the link is withdrawn, the assistant does not open.
        await connector.addBrowserKey()
        #expect(browser.opened.count == 1)
        #expect(browser.opened.first?.absoluteString.hasPrefix("https://family.example.com/join#t=") == true)
        #expect(connector.pending == nil)
        #expect(try await fake.deviceLinks().isEmpty)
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
