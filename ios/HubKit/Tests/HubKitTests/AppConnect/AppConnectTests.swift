import Foundation
import Testing
@testable import HubKit

@Suite("App connect: PKCE, sheet URLs, callback")
struct AppConnectTests {
    static let verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
    static let challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
    static let state = "c3RhdGUtMTYtYnl0ZXM"
    static let code = String(repeating: "A", count: 43)
    let hub = HubOrigin("https://hub.example.org")!

    // MARK: PKCE

    @Test func theChallengeIsRFC7636AppendixB() {
        #expect(AppConnectPKCE.challenge(for: Self.verifier) == Self.challenge)
        let pkce = AppConnectPKCE(verifier: Self.verifier, state: Self.state)
        #expect(pkce?.challenge == Self.challenge)
    }

    @Test func aMadeSetHasTheRightShapes() throws {
        let a = try AppConnectPKCE.make()
        let b = try AppConnectPKCE.make()
        #expect(a.verifier.utf8.count == 43 && a.challenge.utf8.count == 43 && a.state.utf8.count == 22)
        #expect(a.verifier.utf8.allSatisfy(LinkASCII.isBase64URL) && a.state.utf8.allSatisfy(LinkASCII.isBase64URL))
        #expect(a.challenge == AppConnectPKCE.challenge(for: a.verifier))
        #expect(a.verifier != b.verifier && a.state != b.state)
    }

    @Test func aRandomSourceFailureIsAnError() {
        #expect(throws: AppConnectError.noRandomness) {
            try AppConnectPKCE.make { _ in throw AppConnectError.noRandomness }
        }
    }

    @Test func theRandomBytesAreThirtyTwoAndSixteen() throws {
        let seen = Mutex2()
        _ = try AppConnectPKCE.make { n in
            seen.add(n)
            return Data(repeating: 0xFF, count: n)
        }
        #expect(seen.values == [32, 16])
    }

    @Test func aKnownSetIsChecked() {
        #expect(AppConnectPKCE(verifier: String(Self.verifier.dropLast()), state: Self.state) == nil)
        #expect(AppConnectPKCE(verifier: Self.verifier + "A", state: Self.state) == nil)
        #expect(AppConnectPKCE(verifier: Self.verifier, state: "short") == nil)
        #expect(AppConnectPKCE(verifier: String(Self.verifier.dropLast()) + "+", state: Self.state) == nil)
    }

    @Test func theVerifierIsNeverPrinted() throws {
        let pkce = try #require(AppConnectPKCE(verifier: Self.verifier, state: Self.state))
        #expect(!"\(pkce)".contains(Self.verifier) && !String(reflecting: pkce).contains(Self.verifier))
        #expect(!String(describing: Mirror(reflecting: pkce).children.map { "\($0.value)" }).contains(Self.verifier))
    }

    // MARK: Sheet URLs

    @Test func theConnectURLCarriesTheValuesInTheFragment() throws {
        let pkce = try #require(AppConnectPKCE(verifier: Self.verifier, state: Self.state))
        let url = AppConnect.sheetURL(hub: hub, pkce: pkce)
        #expect(url.absoluteString == "https://hub.example.org/connect-app#c=\(Self.challenge)&s=\(Self.state)")
        #expect(url.query == nil)
        #expect(!url.absoluteString.contains(Self.verifier))
    }

    @Test func aPortStaysInTheURL() throws {
        let pkce = try #require(AppConnectPKCE(verifier: Self.verifier, state: Self.state))
        let url = AppConnect.sheetURL(hub: HubOrigin("https://hub.example.org:8443")!, pkce: pkce)
        #expect(url.absoluteString.hasPrefix("https://hub.example.org:8443/connect-app#"))
    }

    @Test func aJoinLinkContinuesInTheSheetWithItsToken() throws {
        let token = String(repeating: "t", count: 43)
        let link = try HubLink(parsing: "https://hub.example.org/join#t=\(token)", appScheme: "familyhub")
        let pkce = try #require(AppConnectPKCE(verifier: Self.verifier, state: Self.state))
        let url = try #require(AppConnect.sheetURL(joining: link, pkce: pkce))
        #expect(url.absoluteString == "https://hub.example.org/join#t=\(token)&c=\(Self.challenge)&s=\(Self.state)")
    }

    @Test func anOpenLinkHasNoTokenSoNoJoinURL() throws {
        let link = try HubLink(parsing: "familyhub://open?hub=https://hub.example.org", appScheme: "familyhub")
        let pkce = try #require(AppConnectPKCE(verifier: Self.verifier, state: Self.state))
        #expect(AppConnect.sheetURL(joining: link, pkce: pkce) == nil)
    }

    // MARK: Callback

    static let issuer = "https%3A%2F%2Fhub.example.org"

    /// `text` with `%CODE`, `%STATE` and `%ISS` filled in.
    static func filled(_ text: String) -> String {
        text.replacingOccurrences(of: "%CODE0", with: code + "A")
            .replacingOccurrences(of: "%CODE%2B", with: String(code.dropLast()) + "%2B")
            .replacingOccurrences(of: "%CODE", with: code).replacingOccurrences(of: "%STATE", with: state)
            .replacingOccurrences(of: "%ISS", with: issuer)
    }

    func parse(_ text: String, state: String = AppConnectTests.state, issuer: HubOrigin? = nil) throws
        -> AppConnectCallback {
        try AppConnectCallback(url: URL(string: text)!, appScheme: "familyhub", expecting: state,
                               issuer: issuer ?? hub)
    }

    @Test func anApprovalGivesTheCodeAndTheIssuer() throws {
        let cb = try parse("familyhub://connect?code=\(Self.code)&state=\(Self.state)&iss=\(Self.issuer)")
        #expect(cb == .approved(code: .init(value: Self.code), issuer: hub))
        #expect(cb.issuer == hub)
        // The order of the parameters does not matter; the scheme and host are case-insensitive.
        #expect(try parse("FamilyHub://Connect?iss=\(Self.issuer)&state=\(Self.state)&code=\(Self.code)") == cb)
    }

    @Test func aCancelIsQuiet() throws {
        let cb = try parse("familyhub://connect?error=cancelled&state=\(Self.state)&iss=\(Self.issuer)")
        #expect(cb == .cancelled(issuer: hub))
    }

    @Test func theIssuerIsReadLikeAHubOrigin() throws {
        // Upper case and a raw (not percent-encoded) origin read the same; a port is part of the origin.
        let upper = try parse("familyhub://connect?error=cancelled&state=\(Self.state)&iss=HTTPS%3A%2F%2FHub.Example.ORG")
        #expect(upper.issuer == hub)
        let raw = try parse("familyhub://connect?error=cancelled&state=\(Self.state)&iss=https://hub.example.org")
        #expect(raw.issuer == hub)
        let port = HubOrigin("https://hub.example.org:8443")!
        #expect(try parse("familyhub://connect?error=cancelled&state=\(Self.state)&iss=https%3A%2F%2Fhub.example.org%3A8443",
                          issuer: port).issuer == port)
    }

    @Test func aWrongStateIsRefusedForBothForms() {
        let other = "b3RoZXItc3RhdGUtMTY"
        #expect(throws: AppConnectCallback.ParseError.stateMismatch) {
            try parse("familyhub://connect?code=\(Self.code)&state=\(other)&iss=\(Self.issuer)")
        }
        #expect(throws: AppConnectCallback.ParseError.stateMismatch) {
            try parse("familyhub://connect?error=cancelled&state=\(other)&iss=\(Self.issuer)")
        }
    }

    @Test(arguments: [
        "https%3A%2F%2Fhub.example.net", // another hub
        "https%3A%2F%2Fhub.example.org%3A8443", // the same host on another port
        "https%3A%2F%2Fsub.hub.example.org", // a subdomain
        "https%3A%2F%2Fexample.org", // a parent domain
        "https%3A%2F%2Fhub.example.org.evil.net", // a look-alike
    ])
    func anotherIssuerIsRefusedForBothForms(issuer: String) {
        #expect(throws: AppConnectCallback.ParseError.issuerMismatch) {
            try parse("familyhub://connect?code=\(Self.code)&state=\(Self.state)&iss=\(issuer)")
        }
        #expect(throws: AppConnectCallback.ParseError.issuerMismatch) {
            try parse("familyhub://connect?error=cancelled&state=\(Self.state)&iss=\(issuer)")
        }
    }

    @Test func theStateIsCheckedBeforeTheIssuer() {
        #expect(throws: AppConnectCallback.ParseError.stateMismatch) {
            try parse("familyhub://connect?code=\(Self.code)&state=b3RoZXItc3RhdGUtMTY&iss=https%3A%2F%2Fhub.example.net")
        }
    }

    @Test(arguments: [
        ("other://connect?code=%CODE&state=%STATE&iss=%ISS", AppConnectCallback.ParseError.notAConnectCallback),
        ("https://connect?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://open?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect/?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect/x?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect.evil?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://user@connect?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect:1?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect", .notAConnectCallback),
        ("familyhub://connect#code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=%ISS#x", .notAConnectCallback),
        ("familyhub:connect?code=%CODE&state=%STATE&iss=%ISS", .notAConnectCallback),
        // A missing `iss`, in either form, is refused: no callback without an issuer.
        ("familyhub://connect?code=%CODE&state=%STATE", .badParameters),
        ("familyhub://connect?error=cancelled&state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&iss=%ISS", .badParameters),
        ("familyhub://connect?state=%STATE&iss=%ISS", .badParameters),
        // A repeated `iss` is refused, even with the same value.
        ("familyhub://connect?code=%CODE&state=%STATE&iss=%ISS&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=%ISS&iss=https%3A%2F%2Fhub.example.net", .badParameters),
        ("familyhub://connect?error=cancelled&state=%STATE&iss=%ISS&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=%ISS&x=1", .badParameters),
        ("familyhub://connect?code=%CODE&code=%CODE&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&error=cancelled&state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&error=cancelled&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?code&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?error=cancelled&state=%STATE&iss=%ISS&", .badParameters),
        ("familyhub://connect?Code=%CODE&state=%STATE&iss=%ISS", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&ISS=%ISS", .badParameters),
        ("familyhub://connect?code=short&state=%STATE&iss=%ISS", .badCode),
        ("familyhub://connect?code=%CODE0&state=%STATE&iss=%ISS", .badCode),
        ("familyhub://connect?code=%CODE%2B&state=%STATE&iss=%ISS", .badCode),
        ("familyhub://connect?code=%CODE&state=short&iss=%ISS", .badState),
        ("familyhub://connect?error=denied&state=%STATE&iss=%ISS", .unknownError),
        ("familyhub://connect?error=&state=%STATE&iss=%ISS", .unknownError),
        // A malformed `iss`: empty, not https, not an origin, an IP address, a path, a bad escape, escaped twice.
        ("familyhub://connect?code=%CODE&state=%STATE&iss=", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=hub.example.org", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=http%3A%2F%2Fhub.example.org", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fhub.example.org%2F", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fhub.example.org%2Fconnect-app", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2F192.168.1.10", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Flocalhost", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fu%40hub.example.org", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fhub.example.org%3Fx%3D1", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%253A%252F%252Fhub.example.org", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fhub.example.org%2", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fhub.example.org%20", .badIssuer),
        ("familyhub://connect?code=%CODE&state=%STATE&iss=https%3A%2F%2Fh%C3%BCb.example.org", .badIssuer),
        ("familyhub://connect?error=cancelled&state=%STATE&iss=%00", .badIssuer),
    ])
    func strictness(text: String, expected: AppConnectCallback.ParseError) {
        #expect(throws: expected) { try parse(Self.filled(text)) }
    }

    @Test func theParserAloneLeavesTheStateAndTheIssuerToTheCaller() throws {
        let url = URL(string: "familyhub://connect?code=\(Self.code)&state=\(Self.state)&iss=\(Self.issuer)")!
        let parsed = try AppConnectCallback.parse(url: url, appScheme: "familyhub")
        #expect(parsed.state == Self.state)
        #expect(parsed.callback.issuer == hub)
    }

    @Test func anEmptySchemeMatchesNothing() {
        #expect(throws: AppConnectCallback.ParseError.notAConnectCallback) {
            try AppConnectCallback(
                url: URL(string: "://connect?error=cancelled&state=\(Self.state)&iss=\(Self.issuer)") ?? URL(string: "x:")!,
                appScheme: "", expecting: Self.state, issuer: hub)
        }
    }

    @Test func theCodeIsNeverPrinted() throws {
        let cb = try parse("familyhub://connect?code=\(Self.code)&state=\(Self.state)&iss=\(Self.issuer)")
        #expect(!"\(cb)".contains(Self.code) && !String(reflecting: cb).contains(Self.code))
    }
}

/// A tiny recorder for the random source's calls.
final class Mutex2: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [Int] = []
    func add(_ n: Int) { lock.withLock { items.append(n) } }
    var values: [Int] { lock.withLock { items } }
}
