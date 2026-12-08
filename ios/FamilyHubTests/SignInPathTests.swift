import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Which hub gets the platform's passkeys: only the exact pair of a built-in origin and an `rp_id` equal to its host.
@Suite("Sign-in path")
@MainActor
struct SignInPathTests {
    private func document(rpID: String, publicURL: String) -> DiscoveryDocument {
        DiscoveryDocument(name: "Family Hub", version: "1.5.0", apiLevel: 1,
                          gatekeeper: .init(nativeLevel: 1, publicURL: publicURL, rpID: rpID, csrfHeader: "X-Family-Hub",
                                            nativeSessions: true, deviceLinks: true, recovery: true))
    }

    private func path(origin: String, rpID: String) async throws -> SignInPath {
        let app = await TestApp.make([], seeded: false)
        let origin = try #require(HubOrigin(origin))
        return app.model.signInPath(origin: origin, document: document(rpID: rpID, publicURL: origin.string))
    }

    @Test func theExactBuiltInPairUsesThePlatform() async throws {
        guard case .platformPasskeys(let relyingParty) = try await path(origin: "https://hub.example.org",
                                                                       rpID: "hub.example.org") else {
            Issue.record("not the platform path")
            return
        }
        #expect(relyingParty.origin.string == "https://hub.example.org")
        #expect(relyingParty.rpID == "hub.example.org")
    }

    @Test func anyOtherPairUsesTheAppsKey() async throws {
        // a hub that names a built-in domain as its rp_id
        #expect(try await path(origin: "https://family.example.com", rpID: "hub.example.org") == .appAuthenticator)
        // a built-in host on another port
        #expect(try await path(origin: "https://hub.example.org:8443", rpID: "hub.example.org") == .appAuthenticator)
        // a built-in origin whose rp_id is a parent domain
        #expect(try await path(origin: "https://hub.example.org", rpID: "example.org") == .appAuthenticator)
        // a subdomain of a built-in host
        #expect(try await path(origin: "https://a.hub.example.org", rpID: "a.hub.example.org") == .appAuthenticator)
    }

    @Test func aHubWhoseRPIDIsNotItsHostOrAParentIsNotAHub() async throws {
        let origin = try #require(HubOrigin("https://family.example.com"))
        let verdict = Discovery.verdict(for: .document(document(rpID: "hub.example.org", publicURL: origin.string)),
                                        linkOrigin: origin)
        #expect(verdict == .notAHub)
    }
}
