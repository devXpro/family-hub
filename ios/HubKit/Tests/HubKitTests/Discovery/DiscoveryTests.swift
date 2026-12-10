import Foundation
import Testing
@testable import HubKit

@Suite("Discovery")
struct DiscoveryTests {
    /// NATIVE.md's example.
    static let native = """
    {
      "name": "Family Hub",
      "version": "1.5.0",
      "api_level": 1,
      "gatekeeper": {
        "native_level": 1,
        "public_url": "https://hub.example.org",
        "rp_id": "hub.example.org",
        "csrf_header": "X-Family-Hub",
        "session_scheme": "Session",
        "native_sessions": true,
        "device_links": true,
        "recovery": true
      },
      "app": {"scheme": "familyhub", "app_store_url": "https://apps.apple.com/app/id0000000000"}
    }
    """

    static func doc(_ json: String = native) throws -> DiscoveryDocument {
        try HubJSON.decoder().decode(DiscoveryDocument.self, from: Data(json.utf8))
    }

    let hub = HubOrigin("https://hub.example.org")!

    @Test func theExampleDecodes() throws {
        let d = try Self.doc()
        #expect(d.name == "Family Hub")
        #expect(d.apiLevel == 1)
        #expect(d.gatekeeper.csrfHeader == "X-Family-Hub")
        #expect(d.gatekeeper.rpID == "hub.example.org")
        #expect(d.app?.scheme == "familyhub")
        #expect(d.origin == hub)
    }

    /// `watch_alerts` (hub v1.9.0): the hub takes a watch's own alert token. A missing key is false.
    @Test func watchAlertsIsFalseUnlessSaid() throws {
        let old = try Self.doc()
        #expect(!old.push && !old.watchAlerts)
        let tail = #""app": {"scheme""#
        let on = try Self.doc(Self.native.replacingOccurrences(
            of: tail, with: #""push": true, "watch_alerts": true, "# + tail))
        #expect(on.push && on.watchAlerts)
        let off = try Self.doc(Self.native.replacingOccurrences(
            of: tail, with: #""push": true, "watch_alerts": false, "# + tail))
        #expect(off.push && !off.watchAlerts)
        let v180 = try Self.doc(Self.native.replacingOccurrences(of: tail, with: #""push": true, "# + tail))
        #expect(v180.push && !v180.watchAlerts)
    }

    @Test func appLinksMayBeNullOrHalfSet() throws {
        let none = try Self.doc(Self.native.replacingOccurrences(
            of: #""app": {"scheme": "familyhub", "app_store_url": "https://apps.apple.com/app/id0000000000"}"#,
            with: #""app": null"#))
        #expect(none.app == nil)
        let half = try Self.doc(Self.native.replacingOccurrences(
            of: #""app_store_url": "https://apps.apple.com/app/id0000000000""#, with: #""app_store_url": null"#)
            .replacingOccurrences(of: #""version": "1.5.0""#, with: #""version": "1.5.0-dev""#))
        #expect(half.app?.scheme == "familyhub")
        #expect(half.app?.appStoreURL == nil)
        #expect(half.version == "1.5.0-dev")
    }

    @Test func theVerdicts() throws {
        let d = try Self.doc()
        #expect(Discovery.verdict(for: .document(d), linkOrigin: hub) == .ok(d))
        #expect(Discovery.verdict(for: .missing, linkOrigin: hub) == .hubTooOld(nil))
        #expect(Discovery.verdict(for: .notAHub, linkOrigin: hub) == .notAHub)

        var old = d
        old.apiLevel = 0
        #expect(Discovery.verdict(for: .document(old), linkOrigin: hub) == .hubTooOld(old))
        var oldNative = d
        oldNative.gatekeeper.nativeLevel = 0
        #expect(Discovery.verdict(for: .document(oldNative), linkOrigin: hub) == .hubTooOld(oldNative))

        var newer = d
        newer.apiLevel = 2
        #expect(Discovery.verdict(for: .document(newer), linkOrigin: hub) == .appTooOld(newer))
        var newerNative = d
        newerNative.gatekeeper.nativeLevel = 2
        #expect(Discovery.verdict(for: .document(newerNative), linkOrigin: hub) == .appTooOld(newerNative))
        // An app that knows level 2 takes it.
        #expect(Discovery.verdict(for: .document(newer), linkOrigin: hub,
                                  requirements: DiscoveryRequirements(maxAPILevel: 2)) == .ok(newer))

        var closed = d
        closed.gatekeeper.nativeSessions = false
        #expect(Discovery.verdict(for: .document(closed), linkOrigin: hub) == .notAllowed(closed))

        let elsewhere = HubOrigin("https://demo.example.net")!
        #expect(Discovery.verdict(for: .document(d), linkOrigin: elsewhere)
                == .originMismatch(expected: elsewhere, found: "https://hub.example.org"))
        // The same origin written differently matches.
        var upper = d
        upper.gatekeeper.publicURL = "https://HUB.example.org:443/"
        #expect(Discovery.verdict(for: .document(upper), linkOrigin: hub) == .ok(upper))

        for broken in [{ (x: inout DiscoveryDocument) in x.gatekeeper.publicURL = "http://hub.example.org" },
                       { $0.gatekeeper.publicURL = "https://hub.example.org/app" },
                       { $0.gatekeeper.sessionScheme = "Bearer" },
                       { $0.gatekeeper.csrfHeader = "" },
                       { $0.gatekeeper.csrfHeader = "X Family" }] {
            var b = d
            broken(&b)
            #expect(Discovery.verdict(for: .document(b), linkOrigin: hub) == .notAHub)
        }
    }

    /// A hub cannot name a domain that is not its own: the RP ID is the host of `public_url` or a parent of it at a
    /// label boundary. Otherwise the app would ask the system for the passkeys of another site on its behalf.
    @Test(arguments: [
        "evil.net", // another domain
        "ample.org", // a suffix of the host that is not at a label boundary
        "hub.example.org.evil.net", // longer than the host
        "app.hub.example.org", // a child of the host
        "org", // a single label
        "", // empty
        "192.0.2.1", // an IP address
        "Example.org", // not canonical (upper case)
        "example.org.", // a trailing dot
        "hub.example.org:443", // not a domain name
    ])
    func anRPIDThatIsNotTheHostOrItsParentIsNotAHub(rpID: String) throws {
        var d = try Self.doc()
        d.gatekeeper.rpID = rpID
        #expect(Discovery.verdict(for: .document(d), linkOrigin: hub) == .notAHub)
    }

    @Test(arguments: ["hub.example.org", "example.org"])
    func theHostOrAParentDomainIsAnRPID(rpID: String) throws {
        var d = try Self.doc()
        d.gatekeeper.rpID = rpID
        #expect(Discovery.verdict(for: .document(d), linkOrigin: hub) == .ok(d))
    }

    /// A hub on another origin that declares another domain's RP ID is not a hub at all.
    @Test func aHubCannotClaimAnotherDomainsRPID() throws {
        let evil = try #require(HubOrigin("https://evil.example.net"))
        var d = try Self.doc(Self.native.replacingOccurrences(of: "https://hub.example.org",
                                                              with: "https://evil.example.net"))
        d.gatekeeper.rpID = "hub.example.org"
        #expect(Discovery.verdict(for: .document(d), linkOrigin: evil) == .notAHub)
    }

    @Test func aPortedHubMayUseItsHostOrAParent() throws {
        let ported = try #require(HubOrigin("https://hub.example.org:8443"))
        var d = try Self.doc(Self.native.replacingOccurrences(of: "https://hub.example.org",
                                                              with: "https://hub.example.org:8443"))
        #expect(Discovery.verdict(for: .document(d), linkOrigin: ported) == .ok(d))
        d.gatekeeper.rpID = "example.org"
        #expect(Discovery.verdict(for: .document(d), linkOrigin: ported) == .ok(d))
    }

    func fetch(_ answer: StubURLProtocol.Outcome) async throws -> (DiscoveryFetch, URLRequest?) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer
        }
        let f = try await Discovery.fetch(origin: origin, identity: testIdentity, configuration: config)
        return (f, log.last?.0)
    }

    @Test func theFetch() async throws {
        let (f, r) = try await fetch(.answer(.json(200, Self.native)))
        #expect(f == .document(try Self.doc()))
        #expect(r?.url?.path == "/.well-known/family-hub")
        #expect(r?.httpMethod == "GET")
        #expect(r?.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(r?.value(forHTTPHeaderField: "User-Agent") == testIdentity.userAgent)

        #expect(try await fetch(.answer(.json(404, #"{"error":"not_found","message":"not found"}"#))).0 == .missing)
        #expect(try await fetch(.answer(.init(status: 404, headers: ["Content-Type": "text/plain"],
                                              body: Data("404 page not found".utf8)))).0 == .missing)
        #expect(try await fetch(.answer(.html(200, "<html>a blog</html>"))).0 == .notAHub)
        #expect(try await fetch(.answer(.json(200, #"{"name":"Something else"}"#))).0 == .notAHub)
    }

    @Test func aFetchThatGetsNoAnswerThrows() async throws {
        await #expect(throws: HubError.unreachable(status: 502, "the hub answered 502 without JSON")) {
            _ = try await fetch(.answer(.html(502)))
        }
        await #expect(throws: HubError.offline) { _ = try await fetch(.failure(.notConnectedToInternet)) }
    }

    @Test func checkAndAClientFromTheDocument() async throws {
        let (origin, config) = StubURLProtocol.register { _, _ in
            .answer(.json(200, Self.native.replacingOccurrences(of: "hub.example.org", with: "other.example.org")))
        }
        let v = try await Discovery.check(linkOrigin: origin, identity: testIdentity, configuration: config)
        guard case .originMismatch = v else {
            Issue.record("expected a mismatch, got \(v)")
            return
        }
        let client = try #require(HubClient(discovery: try Self.doc(), identity: testIdentity,
                                            store: InMemorySessionStore()))
        #expect(client.origin == hub)
        #expect(client.csrfHeader == "X-Family-Hub")
    }
}
