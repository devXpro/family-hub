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

    func parse(_ text: String, state: String = AppConnectTests.state) throws -> AppConnectCallback {
        try AppConnectCallback(url: URL(string: text)!, appScheme: "familyhub", expecting: state)
    }

    @Test func anApprovalGivesTheCode() throws {
        let cb = try parse("familyhub://connect?code=\(Self.code)&state=\(Self.state)")
        #expect(cb == .approved(code: .init(value: Self.code)))
        // The order of the two parameters does not matter; the scheme and host are case-insensitive.
        #expect(try parse("FamilyHub://Connect?state=\(Self.state)&code=\(Self.code)") == cb)
    }

    @Test func aCancelIsQuiet() throws {
        #expect(try parse("familyhub://connect?error=cancelled&state=\(Self.state)") == .cancelled)
    }

    @Test func aWrongStateIsRefusedForBothForms() {
        let other = "b3RoZXItc3RhdGUtMTY"
        #expect(throws: AppConnectCallback.ParseError.stateMismatch) {
            try parse("familyhub://connect?code=\(Self.code)&state=\(other)")
        }
        #expect(throws: AppConnectCallback.ParseError.stateMismatch) {
            try parse("familyhub://connect?error=cancelled&state=\(other)")
        }
    }

    @Test(arguments: [
        ("other://connect?code=%CODE&state=%STATE", AppConnectCallback.ParseError.notAConnectCallback),
        ("https://connect?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://open?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect/?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect/x?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect.evil?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://user@connect?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect:1?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect", .notAConnectCallback),
        ("familyhub://connect#code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect?code=%CODE&state=%STATE#x", .notAConnectCallback),
        ("familyhub:connect?code=%CODE&state=%STATE", .notAConnectCallback),
        ("familyhub://connect?code=%CODE", .badParameters),
        ("familyhub://connect?state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&x=1", .badParameters),
        ("familyhub://connect?code=%CODE&code=%CODE&state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&error=cancelled&state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&state=%STATE&state=%STATE", .badParameters),
        ("familyhub://connect?code=%CODE&&state=%STATE", .badParameters),
        ("familyhub://connect?code&state=%STATE", .badParameters),
        ("familyhub://connect?error=cancelled&state=%STATE&", .badParameters),
        ("familyhub://connect?Code=%CODE&state=%STATE", .badParameters),
        ("familyhub://connect?code=short&state=%STATE", .badCode),
        ("familyhub://connect?code=%CODE0&state=%STATE", .badCode),
        ("familyhub://connect?code=%CODE%2B&state=%STATE", .badCode),
        ("familyhub://connect?code=%CODE&state=short", .badState),
        ("familyhub://connect?error=denied&state=%STATE", .unknownError),
        ("familyhub://connect?error=&state=%STATE", .unknownError),
    ])
    func strictness(text: String, expected: AppConnectCallback.ParseError) {
        let source = text.replacingOccurrences(of: "%CODE0", with: Self.code + "A")
            .replacingOccurrences(of: "%CODE%2B", with: String(Self.code.dropLast()) + "%2B")
            .replacingOccurrences(of: "%CODE", with: Self.code).replacingOccurrences(of: "%STATE", with: Self.state)
        #expect(throws: expected) { try parse(source) }
    }

    @Test func theParserAloneLeavesTheStateToTheCaller() throws {
        let url = URL(string: "familyhub://connect?code=\(Self.code)&state=\(Self.state)")!
        let parsed = try AppConnectCallback.parse(url: url, appScheme: "familyhub")
        #expect(parsed.state == Self.state)
    }

    @Test func anEmptySchemeMatchesNothing() {
        #expect(throws: AppConnectCallback.ParseError.notAConnectCallback) {
            try AppConnectCallback(url: URL(string: "://connect?error=cancelled&state=\(Self.state)") ?? URL(string: "x:")!,
                                   appScheme: "", expecting: Self.state)
        }
    }

    @Test func theCodeIsNeverPrinted() throws {
        let cb = try parse("familyhub://connect?code=\(Self.code)&state=\(Self.state)")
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
