import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// App connect with App Attest (APPATTEST.md "The app"): the flow attests only for a hub that asks, nothing is
/// exchanged when attestation is impossible, a service failure can be retried with the same code, and a hub that
/// refuses the proof stops it for good.
@Suite("App connect: App Attest")
@MainActor
struct AppAttestFlowTests {
    private struct Rig {
        let app: TestApp
        let sheet: FakeWebSheet
        let scripted: ScriptedHub
        let attester: FakeAppAttester
        let hub: FakeHub
    }

    private func rig(hubAsks: Bool = true, attester: FakeAppAttester = FakeAppAttester()) async -> Rig {
        let hub = FakeHub(conditions: FakeHub.Conditions(appConnect: true, appAttest: hubAsks), stepUpFresh: true,
                          origin: TestOrigins.other)
        let sheet = FakeWebSheet(hubs: [hub])
        let scripted = ScriptedHub(hub)
        let app = await TestApp.make([hub], scripted: [scripted], seeded: false, webSheet: sheet, attester: attester)
        return Rig(app: app, sheet: sheet, scripted: scripted, attester: attester, hub: hub)
    }

    private func signInStep(_ rig: Rig) async throws -> SignInFlow {
        let onboarding = try #require(rig.app.model.rootOnboarding)
        onboarding.signIn(to: rig.hub.origin)
        guard case .signIn(let flow)? = onboarding.path.last else { throw CancellationError() }
        await flow.start()
        return flow
    }

    private func scannedLink(_ rig: Rig) async throws -> LinkFlow {
        let url = try await rig.hub.makeLink(.member)
        rig.app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await rig.app.model.linkTask?.value
        return try #require(rig.app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
    }

    // MARK: When it attests

    @Test func aHubThatAsksGetsAnAttestationOfAFreshKeyAndAcceptsIt() async throws {
        let rig = await rig()
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(flow.footnote == .normal)
        #expect(rig.app.model.active?.state == .ready)
        let sent = await rig.scripted.attestations
        #expect(sent.count == 1)
        let attestation = try #require(sent.first ?? nil)
        #expect(rig.attester.keys == [attestation.keyID], "one new key for the attempt")
        #expect(rig.attester.hashes.count == 1 && rig.attester.hashes[0].count == 32)
        // The fake hub accepted it only because it is bound to this hub, this code and this verifier.
        let audit = try await rig.hub.accountAudit().first { $0.action == "auth.app-connect.exchange" }
        #expect(audit?.detail["attested_app"] == FakeHub.attestedApp)
    }

    @Test func aHubThatDoesNotAskIsNeverAttestedAndStillConnects() async throws {
        let rig = await rig(hubAsks: false)
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(rig.app.model.active?.state == .ready)
        #expect(await rig.scripted.attestations.count == 1)
        #expect(await rig.scripted.attestations.first! == nil, "no key_id and no attestation are sent")
        #expect(rig.attester.keys.isEmpty && rig.attester.hashes.isEmpty)
    }

    @Test func aNewAttemptMakesANewKey() async throws {
        let rig = await rig()
        let first = try await signInStep(rig)
        await first.connectThroughSite()
        let again = SignInFlow(origin: rig.hub.origin, hub: nil, model: rig.app.model)
        await again.start()
        await again.connectThroughSite()
        #expect(rig.attester.keys.count == 2 && Set(rig.attester.keys).count == 2)
    }

    // MARK: When it is impossible

    @Test func anUnsupportedIPhoneStopsBeforeTheSheetAndExchangesNothing() async throws {
        let rig = await rig(attester: FakeAppAttester(supported: false))
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(flow.footnote == .cannotAttest)
        #expect(rig.sheet.opened.isEmpty, "no point in signing in on the page first")
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(rig.attester.keys.isEmpty)
        #expect(rig.app.model.hubs.isEmpty)
    }

    @Test func anUnsupportedIPhoneIsFineForAHubThatDoesNotAsk() async throws {
        let rig = await rig(hubAsks: false, attester: FakeAppAttester(supported: false))
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(rig.app.model.active?.state == .ready)
    }

    @Test(arguments: [FakeAppAttester.Behavior.failsToGenerate, .failsToAttest])
    func aServiceFailureExchangesNothingAndOffersARetry(behavior: FakeAppAttester.Behavior) async throws {
        let rig = await rig(attester: FakeAppAttester(behavior: behavior))
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(flow.footnote == .attestFailed)
        #expect(rig.sheet.opened.count == 1)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
        #expect(rig.app.model.hubs.isEmpty)

        // The retry needs no second sign-in on the page: the grant is intact, and the key is a new one.
        rig.attester.behavior = .works
        await flow.retryAttestation()
        #expect(flow.footnote == .normal)
        #expect(rig.sheet.opened.count == 1)
        #expect(await rig.scripted.count("exchangeAppConnect") == 1)
        #expect(rig.app.model.active?.state == .ready)
    }

    @Test func aRetryThatFailsAgainStaysRetryable() async throws {
        let rig = await rig(attester: FakeAppAttester(behavior: .failsToAttest))
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        await flow.retryAttestation()
        #expect(flow.footnote == .attestFailed)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
    }

    @Test func aHubThatRefusesTheProofStopsForGood() async throws {
        let rig = await rig(attester: FakeAppAttester(behavior: .attestsGarbage))
        let flow = try await signInStep(rig)
        await flow.connectThroughSite()
        #expect(flow.footnote == .cannotAttest)
        #expect(await rig.scripted.count("exchangeAppConnect") == 1)
        #expect(await rig.scripted.count("registerBegin") == 0)
        #expect(rig.app.model.hubs.isEmpty)
        // Nothing to retry: the retry button belongs to a service failure only.
        await flow.retryAttestation()
        #expect(await rig.scripted.count("exchangeAppConnect") == 1)
    }

    // MARK: A scanned link

    @Test func aScannedLinkAttestsToo() async throws {
        let rig = await rig()
        let flow = try await scannedLink(rig)
        await flow.confirmHub()
        #expect(rig.attester.keys.count == 1)
        #expect(rig.app.model.active?.state == .ready)
        #expect(rig.app.model.rootOnboarding == nil)
    }

    @Test func aScannedLinkOnAnUnsupportedIPhoneStopsBeforeTheSheet() async throws {
        let rig = await rig(attester: FakeAppAttester(supported: false))
        let flow = try await scannedLink(rig)
        await flow.confirmHub()
        #expect(flow.phase == .problem(.cannotAttest))
        #expect(rig.sheet.opened.isEmpty)
        #expect(await rig.scripted.count("exchangeAppConnect") == 0)
    }

    @Test func aScannedLinkRetriesTheAttestationWithoutOpeningTheSheetAgain() async throws {
        let rig = await rig(attester: FakeAppAttester(behavior: .failsToAttest))
        let flow = try await scannedLink(rig)
        await flow.confirmHub()
        #expect(flow.phase == .problem(.attestFailed))
        #expect(rig.sheet.opened.count == 1)

        rig.attester.behavior = .works
        await flow.retry()
        #expect(rig.sheet.opened.count == 1, "the invite was redeemed on the page already: no second sheet")
        #expect(await rig.scripted.count("exchangeAppConnect") == 1)
        #expect(rig.app.model.active?.state == .ready)
        #expect(rig.app.model.rootOnboarding == nil)
    }

    // MARK: The words

    @Test func theRefusalHasWordsOfItsOwn() {
        #expect(HubErrorText.of(.attestationInvalid).key == "ios.attest.unsupported.text")
    }
}
