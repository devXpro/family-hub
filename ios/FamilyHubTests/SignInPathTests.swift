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
        #expect(try await path(origin: "https://hub.example.org", rpID: "hub.example.org") == .platformPasskeys)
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

    @Test func anRPIDMustBeTheHostOrAParentAtALabelBoundary() throws {
        let origin = try #require(HubOrigin("https://hub.example.org"))
        #expect(AppModel.rpIDFits("hub.example.org", origin: origin))
        #expect(AppModel.rpIDFits("example.org", origin: origin))
        #expect(!AppModel.rpIDFits("ample.org", origin: origin))
        #expect(!AppModel.rpIDFits("b.example.org", origin: origin))
        #expect(!AppModel.rpIDFits("family.example.com", origin: origin))
        #expect(!AppModel.rpIDFits("", origin: origin))
    }
}
