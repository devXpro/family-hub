import Foundation
@testable import HubKit
import Testing

/// The one link parser (`docs/NATIVE.md` of the gatekeeper, "Links, QR codes and app links").
@Suite("Hub links")
struct HubLinkTests {
    static let scheme = "familyhub"
    /// A made-up token: 43 base64url characters.
    static let token = "Zm9vYmFyLXRlc3QtdG9rZW4tMDEyMzQ1Njc4OWFiY2Q"

    static func parse(_ text: String) throws(HubLink.ParseError) -> HubLink {
        try HubLink(parsing: text, appScheme: scheme)
    }

    static func origin(_ text: String) throws -> HubOrigin {
        try #require(HubOrigin(text))
    }

    // MARK: Web links: https://<host>[:port]/join#t=<token>

    @Test(arguments: [
        ("https://hub.example.org/join#t=\(token)", "https://hub.example.org"),
        ("https://hub.example.org:8443/join#t=\(token)", "https://hub.example.org:8443"),
        ("https://hub.example.org:443/join#t=\(token)", "https://hub.example.org"),
        ("HTTPS://Hub.Example.ORG/join#t=\(token)", "https://hub.example.org"),
        ("https://hub.example.org/join#x=1&t=\(token)&y", "https://hub.example.org"),
        ("https://hub.example.org/join#&&t=\(token)&", "https://hub.example.org"),
        ("https://hub.example.org/join?utm_source=chat#t=\(token)", "https://hub.example.org"),
        ("  https://hub.example.org/join#t=\(token)\n", "https://hub.example.org"),
        ("https://localhost:8443/join#t=\(token)", "https://localhost:8443"),
        // A look-alike that is plain ASCII is read as the host it really is, which the app shows before saving.
        ("https://hub.example.org.evil.example/join#t=\(token)", "https://hub.example.org.evil.example"),
    ])
    func aJoinLinkGivesTheHubAndTheToken(text: String, hub: String) throws {
        let link = try Self.parse(text)
        #expect(link == .join(hub: try Self.origin(hub), token: HubLink.Token(value: Self.token)))
        #expect(link.hub.string == hub)
        #expect(link.token?.value == Self.token)
    }

    @Test func aUniversalLinkURLIsParsedTheSameWay() throws {
        let url = try #require(URL(string: "https://hub.example.org/join#t=\(Self.token)"))
        let link = try HubLink(url: url, appScheme: Self.scheme)
        #expect(link == .join(hub: try Self.origin("https://hub.example.org"), token: HubLink.Token(value: Self.token)))
    }

    @Test(arguments: [
        ("http://hub.example.org/join#t=\(token)", HubLink.ParseError.notHTTPS),
        ("ftp://hub.example.org/join#t=\(token)", .unsupported),
        ("hub.example.org/join#t=\(token)", .unsupported),
        ("https:/hub.example.org/join#t=\(token)", .unsupported),
        ("https:hub.example.org/join#t=\(token)", .unsupported),
        ("mailto:alice@example.com", .unsupported),
        ("javascript://hub.example.org/join#t=\(token)", .unsupported),
        ("", .unsupported),
        ("   \n", .unsupported),
    ])
    func otherSchemesAreRefused(text: String, error: HubLink.ParseError) {
        #expect(throws: error, "\(text)") { try Self.parse(text) }
    }

    @Test(arguments: [
        "https://alice@hub.example.org/join#t=\(token)",
        "https://alice:secret@hub.example.org/join#t=\(token)",
        "https://hub.example.org@evil.example/join#t=\(token)",
        "https://hub.example.org:443@evil.example/join#t=\(token)",
        "https://evil.example\\@hub.example.org/join#t=\(token)",
    ])
    func userInfoIsRefused(text: String) {
        #expect(throws: HubLink.ParseError.userInfo, "\(text)") { try Self.parse(text) }
    }

    @Test(arguments: [
        "https://hub.example.org/join/#t=\(token)",
        "https://hub.example.org/JOIN#t=\(token)",
        "https://hub.example.org//join#t=\(token)",
        "https://hub.example.org/join;x#t=\(token)",
        "https://hub.example.org/j%6Fin#t=\(token)",
        "https://hub.example.org/join/extra#t=\(token)",
        "https://hub.example.org/joinx#t=\(token)",
        "https://hub.example.org/setup#t=\(token)",
        "https://hub.example.org/#t=\(token)",
        "https://hub.example.org#t=\(token)",
        "https://hub.example.org/./join#t=\(token)",
        "https://evil.example#@hub.example.org/join#t=\(token)",
    ])
    func everyOtherPathIsRefused(text: String) {
        #expect(throws: HubLink.ParseError.wrongPath, "\(text)") { try Self.parse(text) }
    }

    @Test(arguments: [
        "https://hub.example.org/join",
        "https://hub.example.org/join#",
        "https://hub.example.org/join#x=1&y=2",
        "https://hub.example.org/join?t=\(token)", // in the query, where proxies and logs see it: not a token
        "https://hub.example.org/join#T=\(token)",
        "https://hub.example.org/join#%74=\(token)",
    ])
    func aJoinLinkWithoutATokenIsRefused(text: String) {
        #expect(throws: HubLink.ParseError.missingToken, "\(text)") { try Self.parse(text) }
    }

    /// 42 characters.
    static let shortToken = String(token.dropLast())

    static let badTokenFragments: [String] = [
        "t=\(shortToken)",
        "t=\(token)A", // 44 characters
        "t=",
        "t",
        "t=\(shortToken)+",
        "t=\(shortToken)/",
        "t=\(shortToken)=",
        "t=\(shortToken).",
        "t=\(token.dropLast(3))%41",
        "t=\(token)&t=\(token)",
        "t=\(token)#t=\(token)",
    ]

    @Test(arguments: badTokenFragments)
    func aBadTokenIsRefused(fragment: String) {
        #expect(throws: HubLink.ParseError.badToken, "\(fragment)") {
            try Self.parse("https://hub.example.org/join#\(fragment)")
        }
    }

    @Test(arguments: [
        ("https://hub.ex\u{0430}mple.org/join#t=\(token)", HubLink.ParseError.invalidCharacters), // Cyrillic a
        ("https://hub\u{3002}example\u{3002}org/join#t=\(token)", .invalidCharacters), // ideographic full stops
        ("https://hub.example.org /join#t=\(token)", .invalidCharacters),
        ("https://hub.example.org/join#t=\(token)\u{0}", .invalidCharacters),
        ("https://hub.example.org./join#t=\(token)", .badHost),
        ("https://hub..example.org/join#t=\(token)", .badHost),
        ("https://.hub.example.org/join#t=\(token)", .badHost),
        ("https://-hub.example.org/join#t=\(token)", .badHost),
        ("https://hub-.example.org/join#t=\(token)", .badHost),
        ("https://hub_1.example.org/join#t=\(token)", .badHost),
        // Internationalized labels: Foundation would show them decoded, a look-alike's usual disguise.
        ("https://xn--hb-1ka.example.org/join#t=\(token)", .badHost),
        ("https://hub.XN--e1afmkfd.org/join#t=\(token)", .badHost),
        ("https://hub.example.org%2eevil.example/join#t=\(token)", .badHost),
        ("https://hub.example.org\\.evil.example/join#t=\(token)", .badHost),
        ("https://192.168.1.10/join#t=\(token)", .badHost),
        ("https://2130706433/join#t=\(token)", .badHost),
        ("https://0x7f.1/join#t=\(token)", .badHost),
        ("https://hub.0x7f/join#t=\(token)", .badHost),
        ("https://[::1]/join#t=\(token)", .badHost),
        ("https://[::1]:8443/join#t=\(token)", .badHost),
        ("https:///join#t=\(token)", .badHost),
        ("https://:8443/join#t=\(token)", .badHost),
        ("https://\(String(repeating: "a", count: 64)).example.org/join#t=\(token)", .badHost),
        ("https://\(Array(repeating: "abcdefghi", count: 26).joined(separator: ".")).org/join#t=\(token)", .badHost),
    ])
    func aHostThatIsNotAPlainDNSNameIsRefused(text: String, error: HubLink.ParseError) {
        #expect(throws: error, "\(text)") { try Self.parse(text) }
    }

    @Test(arguments: ["", "0", "08443", "65536", "99999", "123456", "abc", "-1", "+443", "84 43"])
    func aBadPortIsRefused(port: String) {
        #expect(throws: (port == "84 43" ? HubLink.ParseError.invalidCharacters : .badPort), "\(port)") {
            try Self.parse("https://hub.example.org:\(port)/join#t=\(Self.token)")
        }
    }

    @Test func theLongestHostAndLabelAreAccepted() throws {
        let label = String(repeating: "a", count: 63)
        #expect(try Self.parse("https://\(label).example.org/join#t=\(Self.token)").hub.host == "\(label).example.org")
        let host = Array(repeating: "abcdefghi", count: 25).joined(separator: ".") + ".org" // 253 characters
        #expect(host.count == 253)
        #expect(try Self.parse("https://\(host)/join#t=\(Self.token)").hub.host == host)
        #expect(try Self.parse("https://hub.example.org:65535/join#t=\(Self.token)").hub.port == 65535)
        #expect(try Self.parse("https://hub.example.org:1/join#t=\(Self.token)").hub.port == 1)
    }

    // MARK: App links: <scheme>://open?hub=<origin>[&kind=…]

    @Test(arguments: [
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=device", "https://hub.example.org",
         HubLink.Kind?.some(.device)),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=invite", "https://hub.example.org", .invite),
        ("familyhub://open?kind=recovery&hub=https%3A%2F%2Fhub.example.org", "https://hub.example.org", .recovery),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org", "https://hub.example.org", nil),
        ("familyhub://open?hub=https://hub.example.org:8443", "https://hub.example.org:8443", nil),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%3A443", "https://hub.example.org", nil),
        ("FamilyHub://OPEN?hub=HTTPS%3A%2F%2FHub.Example.org", "https://hub.example.org", nil),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&utm=1&&x", "https://hub.example.org", nil),
        ("  familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=device\n", "https://hub.example.org", .device),
    ])
    func anAppLinkGivesTheHubAndAKindHint(text: String, hub: String, kind: HubLink.Kind?) throws {
        let link = try Self.parse(text)
        #expect(link == .open(hub: try Self.origin(hub), kind: kind))
        #expect(link.token == nil)
    }

    @Test func anAppLinkNeverCarriesAToken() throws {
        for text in [
            "familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=device&t=\(Self.token)",
            "familyhub://open?t=\(Self.token)&hub=https%3A%2F%2Fhub.example.org",
            "familyhub://open?hub=https%3A%2F%2Fhub.example.org#t=\(Self.token)",
            "familyhub://open?hub=https%3A%2F%2Fhub.example.org&t=\(Self.token)&t=\(Self.token)",
        ] {
            let link = try Self.parse(text)
            #expect(link.token == nil, "\(text)")
            #expect(link.hub.string == "https://hub.example.org")
            #expect(!String(describing: link).contains(Self.token))
        }
    }

    @Test func anAppLinkURLIsParsedTheSameWay() throws {
        let url = try #require(URL(string: "familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=device"))
        #expect(try HubLink(url: url, appScheme: Self.scheme)
            == .open(hub: try Self.origin("https://hub.example.org"), kind: .device))
    }

    @Test(arguments: [
        ("otherapp://open?hub=https%3A%2F%2Fhub.example.org", HubLink.ParseError.unsupported),
        ("familyhubx://open?hub=https%3A%2F%2Fhub.example.org", .unsupported),
        ("familyhub:open?hub=https%3A%2F%2Fhub.example.org", .unsupported),
        ("familyhub://join?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub://alice@open?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub://open:80?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub://open/?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub://open/join?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub:///open?hub=https%3A%2F%2Fhub.example.org", .badAppLink),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&hub=https%3A%2F%2Fevil.example", .badAppLink),
        ("familyhub://open", .missingHub),
        ("familyhub://open?", .missingHub),
        ("familyhub://open?kind=device", .missingHub),
        ("familyhub://open#hub=https%3A%2F%2Fhub.example.org", .missingHub),
        ("familyhub://open?HUB=https%3A%2F%2Fhub.example.org", .missingHub),
        ("familyhub://open?hub=http%3A%2F%2Fhub.example.org", .notHTTPS),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%2F", .notAnOrigin),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%2Fjoin", .notAnOrigin),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%3Fx%3D1", .notAnOrigin),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%23t%3Dx", .notAnOrigin),
        ("familyhub://open?hub=hub.example.org", .notAnOrigin),
        ("familyhub://open?hub=", .notAnOrigin),
        ("familyhub://open?hub=%ZZ", .notAnOrigin),
        ("familyhub://open?hub=https%3A%2F%2Falice%40hub.example.org", .userInfo),
        ("familyhub://open?hub=https%3A%2F%2F192.168.1.10", .badHost),
        ("familyhub://open?hub=https%3A%2F%2Fhub.ex%D0%B0mple.org", .invalidCharacters),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%20", .invalidCharacters),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org%3A0", .badPort),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=admin", .badKind),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=Device", .badKind),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=", .badKind),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind", .badKind),
        ("familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=device&kind=device", .badKind),
    ])
    func aBadAppLinkIsRefused(text: String, error: HubLink.ParseError) {
        #expect(throws: error, "\(text)") { try Self.parse(text) }
    }

    @Test func theAppSchemeMustBeACustomScheme() throws {
        let appLink = "familyhub://open?hub=https%3A%2F%2Fhub.example.org"
        #expect(throws: HubLink.ParseError.unsupported) { try HubLink(parsing: appLink, appScheme: "") }
        #expect(throws: HubLink.ParseError.unsupported) { try HubLink(parsing: appLink, appScheme: "family hub") }
        #expect(throws: HubLink.ParseError.unsupported) { try HubLink(parsing: appLink, appScheme: "1familyhub") }
        // https is never the app's scheme: an https link is always a web link.
        #expect(throws: HubLink.ParseError.wrongPath) {
            try HubLink(parsing: "https://open?hub=https%3A%2F%2Fhub.example.org", appScheme: "https")
        }
        #expect(try HubLink(parsing: "fh.app-1+x://open?hub=https%3A%2F%2Fhub.example.org", appScheme: "fh.app-1+x")
            .hub.string == "https://hub.example.org")
    }

    // MARK: QR codes

    @Test func aQRCodeHoldsEitherForm() throws {
        let web = "https://hub.example.org/join#t=\(Self.token)"
        let app = "familyhub://open?hub=https%3A%2F%2Fhub.example.org&kind=invite"
        #expect(try Self.parse(web).token?.value == Self.token)
        #expect(try Self.parse(app) == .open(hub: try Self.origin("https://hub.example.org"), kind: .invite))
        #expect(throws: HubLink.ParseError.unsupported) { try Self.parse("WIFI:S:home;T:WPA;P:secret;;") }
        #expect(throws: HubLink.ParseError.invalidCharacters) { try Self.parse("Alice's hub: \(web)") }
    }

    // MARK: Origins

    @Test(arguments: [
        ("https://hub.example.org", "https://hub.example.org"),
        ("HTTPS://HUB.EXAMPLE.ORG", "https://hub.example.org"),
        ("https://hub.example.org:443", "https://hub.example.org"),
        ("https://hub.example.org:8443", "https://hub.example.org:8443"),
    ])
    func anOriginIsReadStrictly(text: String, canonical: String) throws {
        let origin = try HubLink.origin(text)
        #expect(origin.string == canonical)
        #expect(origin == HubOrigin(canonical))
    }

    @Test(arguments: [
        ("https://hub.example.org/", HubLink.ParseError.notAnOrigin),
        ("https://hub.example.org/join", .notAnOrigin),
        ("https://hub.example.org?x", .notAnOrigin),
        ("https://hub.example.org#x", .notAnOrigin),
        ("hub.example.org", .notAnOrigin),
        ("wss://hub.example.org", .notAnOrigin),
        ("http://hub.example.org", .notHTTPS),
        ("https://alice@hub.example.org", .userInfo),
        ("https://hub.example.org:", .badPort),
        ("https://10.0.0.1", .badHost),
        ("https://hub.exаmple.org", .invalidCharacters),
    ])
    func anOriginWithAnythingElseIsRefused(text: String, error: HubLink.ParseError) {
        #expect(throws: error, "\(text)") { try HubLink.origin(text) }
    }

    // MARK: The token is a secret

    @Test func printingALinkNeverShowsItsToken() throws {
        let link = try Self.parse("https://hub.example.org/join#t=\(Self.token)")
        let token = try #require(link.token)
        #expect(!String(describing: link).contains(Self.token))
        #expect(!String(reflecting: link).contains(Self.token))
        #expect(!"\(token)".contains(Self.token))
        var dumped = ""
        dump(link, to: &dumped)
        #expect(!dumped.contains(Self.token))
    }
}
