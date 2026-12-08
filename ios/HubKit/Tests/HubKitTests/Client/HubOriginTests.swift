import Foundation
@testable import HubKit
import Testing

/// The one rule for a hub's address, with the inputs a hostile link, QR code or discovery document would send.
@Suite("HubOrigin")
struct HubOriginTests {
    @Test(arguments: [
        ("https://hub.example.org", "https://hub.example.org"),
        ("https://Hub.Example.ORG/", "https://hub.example.org"),
        ("HTTPS://hub.example.org:443", "https://hub.example.org"),
        ("HtTpS://hub.example.org:443/", "https://hub.example.org"),
        ("https://hub.example.org:8443", "https://hub.example.org:8443"),
        ("https://hub.example.org:1", "https://hub.example.org:1"),
        ("https://hub.example.org:65535/", "https://hub.example.org:65535"),
        ("https://example.org", "https://example.org"),
        ("https://a-b.c1.example.org", "https://a-b.c1.example.org"),
        ("https://1.example.org", "https://1.example.org"),
        ("https://hub.example.xn--p1ai", "https://hub.example.xn--p1ai"),
    ])
    func accepted(input: String, normal: String) throws {
        let origin = try #require(HubOrigin(input))
        #expect(origin.string == normal)
        #expect(origin.description == normal)
        #expect(HubOrigin(normal) == origin)
    }

    @Test(arguments: ["http://hub.example.org", "https://hub.example.org/join", "https://u:p@hub.example.org",
                      "https://hub.example.org?x=1", "https://hub.example.org#t=abc", "https://", "hub.example.org",
                      "familyhub://open?hub=x", ""])
    func refused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    // MARK: Nothing is decoded

    /// The look-alike of apple.com that started this: Foundation's `host` shows it in Cyrillic.
    @Test func aPunycodeHomographStaysPunycode() throws {
        let origin = try #require(HubOrigin("https://xn--80ak6aa92e.com"))
        #expect(origin.host == "xn--80ak6aa92e.com")
        #expect(origin.string == "https://xn--80ak6aa92e.com")
        #expect(origin.url.absoluteString == "https://xn--80ak6aa92e.com")
        #expect(origin != HubOrigin("https://apple.com"))
        #expect(origin.string.utf8.allSatisfy { $0 < 0x80 })
        // The same name in any case is the same origin; the Unicode spelling is not an origin at all.
        #expect(HubOrigin("https://XN--80AK6AA92E.com") == origin)
        #expect(HubOrigin("https://\u{0430}\u{0440}\u{0440}\u{04CF}\u{0435}.com") == nil)
    }

    @Test(arguments: [
        "https://hub.example.org%22x",
        "https://hub.example.org%2e",
        "https://hub%2eexample.org",
        "https://hub.example%2Eorg",
        "https://hub.example.org%00",
        "https://hub.example.org%2fevil.example",
        "https://hub.example.org%40evil.example",
        "https://hub.example.org%",
        "https://%68ub.example.org",
        "https://hub.example.org:%34%34%33",
    ])
    func aPercentEscapeIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    @Test(arguments: [
        "https://hub.exаmple.org", // Cyrillic a
        "https://hub.example.org\u{3002}", // ideographic full stop
        "https://hub\u{FF0E}example.org", // fullwidth full stop
        "https://hub.example.\u{FF4F}rg", // fullwidth o
        "https://hub.example.org\u{200B}", // zero-width space
        "https://hub.\u{FB01}.org", // ligature
        "https://h\u{FF1A}443", // fullwidth colon
        "https://hub.example.org/\u{202E}",
        "https://h\u{00FC}b.example.org",
    ])
    func aNonASCIICharacterIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    @Test(arguments: [" https://hub.example.org", "https://hub.example.org ", "https://hub.example.org\n",
                      "\thttps://hub.example.org", "https://hub .example.org", "https://hub.example.org\u{0}",
                      "https://hub.example.org\r\n", "https:// hub.example.org", "https://hub.example.org:443 "])
    func whiteSpaceAndControlCharactersAreRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    // MARK: Hosts

    @Test(arguments: [
        "https://127.0.0.1", "https://127.0.0.1:8443", "https://10.0.0.1/", "https://192.168.1.10",
        "https://2130706433", "https://0x7f.1", "https://0x7f.0.0.1", "https://0177.0.0.1", "https://1.2.3.4.5",
        "https://hub.0x7f", "https://hub.123", "https://[::1]", "https://[::1]:8443", "https://[::ffff:127.0.0.1]",
        "https://[2001:db8::1]/", "https://::1", "https://[::1", "https://::1]", "https://[hub.example.org]",
    ])
    func anIPAddressIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    @Test(arguments: [
        "https://localhost", "https://hub", "https://.", "https://..", "https://.hub.example.org",
        "https://hub.example.org.", "https://hub.example.org./", "https://hub.example.org.:8443",
        "https://hub..example.org", "https://.example.org", "https://hub.example.", "https://-hub.example.org",
        "https://hub-.example.org", "https://hub.-example.org", "https://hub.example-.org", "https://hub_1.example.org",
        "https://hub.example.org\\", "https://hub.example.org\\.evil.example", "https://hub!.example.org",
        "https://hub*.example.org", "https://hub.example.org,evil.example", "https://hub.example.org;x",
        "https://hub example.org", "https://hub.example.org'", "https://hub.example.org\"", "https://hub.example.org<",
        "https://:8443", "https://:", "https:///", "https:///hub.example.org", "https://hub.example.org:8443:9",
        "https://hub.example.org::8443",
    ])
    func aHostThatIsNotAPlainDNSNameIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    @Test func labelAndHostLengthsAreBounded() {
        let sixtyThree = String(repeating: "a", count: 63)
        #expect(HubOrigin("https://\(sixtyThree).example.org") != nil)
        #expect(HubOrigin("https://\(sixtyThree)a.example.org") == nil)
        #expect(HubOrigin("https://hub.\(sixtyThree)a") == nil)

        // 253 bytes in all is the limit: 3 labels of 63 + a label of 61 + 3 dots = 253.
        let ok = [sixtyThree, sixtyThree, sixtyThree, String(repeating: "b", count: 61)].joined(separator: ".")
        #expect(ok.utf8.count == 253)
        #expect(HubOrigin("https://\(ok)") != nil)
        #expect(HubOrigin("https://\(ok)c") == nil)
        let many = Array(repeating: "abcdefghi", count: 26).joined(separator: ".") + ".org"
        #expect(many.utf8.count > 253)
        #expect(HubOrigin("https://\(many)") == nil)
    }

    @Test func aHostIsLowercasedOnlyAsASCII() throws {
        #expect(try #require(HubOrigin("https://HuB.ExAmPlE.OrG")).host == "hub.example.org")
        #expect(try #require(HubOrigin("https://HUB.EXAMPLE.XN--P1AI")).host == "hub.example.xn--p1ai")
        // The Kelvin sign lowercases to "k" in Unicode; it is not ASCII, so it is not a host.
        #expect(HubOrigin("https://\u{212A}.example.org") == nil)
    }

    // MARK: Scheme

    @Test(arguments: [
        "http://hub.example.org", "HTTP://hub.example.org", "ftp://hub.example.org", "wss://hub.example.org",
        "https:hub.example.org", "https:/hub.example.org", "https:\\\\hub.example.org", "//hub.example.org",
        "https//hub.example.org", "https ://hub.example.org", "httpss://hub.example.org", "xhttps://hub.example.org",
        "javascript://hub.example.org", "file:///hub.example.org", "hub.example.org:443",
    ])
    func onlyHTTPSIsAnOrigin(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    // MARK: Ports

    @Test(arguments: [
        ("https://hub.example.org:443", nil), ("https://hub.example.org:443/", nil),
        ("https://hub.example.org:8443", 8443), ("https://hub.example.org:1", 1),
        ("https://hub.example.org:65535", 65535), ("https://hub.example.org:444", 444),
    ] as [(String, Int?)])
    func aPortIsReadAndDefaultsAreDropped(input: String, port: Int?) throws {
        let origin = try #require(HubOrigin(input))
        #expect(origin.port == port)
        #expect(origin.host == "hub.example.org")
        #expect(origin.url.port == port)
    }

    @Test(arguments: ["", "0", "00443", "0443", "08443", "65536", "99999", "123456", "abc", "-1", "+443", "4 43",
                      "0x1BB", "443.0", "4_43", "\u{0664}\u{0664}\u{0663}"])
    func aBadPortIsRefused(port: String) {
        #expect(HubOrigin("https://hub.example.org:\(port)") == nil)
        #expect(HubOrigin("https://hub.example.org:\(port)/") == nil)
    }

    // MARK: User info and what follows the authority

    @Test(arguments: [
        "https://alice@hub.example.org", "https://alice:secret@hub.example.org", "https://@hub.example.org",
        "https://:@hub.example.org", "https://hub.example.org@evil.example", "https://hub.example.org:443@evil.example",
        "https://hub.example.org:pw@evil.example", "https://alice@hub.example.org/", "https://a@b@hub.example.org",
    ])
    func userInfoIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    @Test(arguments: [
        "https://hub.example.org//", "https://hub.example.org/join", "https://hub.example.org/x/", "https://hub.example.org/?",
        "https://hub.example.org?", "https://hub.example.org?x=1", "https://hub.example.org/?x=1", "https://hub.example.org#",
        "https://hub.example.org#x", "https://hub.example.org/#x", "https://hub.example.org:8443/join#t=abc",
        "https://hub.example.org/.", "https://hub.example.org/..", "https://hub.example.org/%2f",
        "https://hub.example.org\\", "https://hub.example.org/\\",
    ])
    func anythingAfterTheAuthorityButASlashIsRefused(input: String) {
        #expect(HubOrigin(input) == nil)
    }

    // MARK: The URL

    /// `url` never force-unwraps: an origin exists only when its URL does. Walk hosts built from every allowed
    /// character and every port shape and check that each origin's URL is exactly its text.
    @Test func everyOriginHasItsURL() throws {
        var hosts = ["hub.example.org", "a.b", "0.a", "9-9.zz", "xn--80ak6aa92e.com", "a--b.example.org", "xn--.example.org",
                     String(repeating: "z", count: 63) + ".org"]
        for char in "abcdefghijklmnopqrstuvwxyz0123456789-" {
            hosts.append("a\(char)a.example.org")
            hosts.append("\(char)a.example.org")
        }
        var valid = 0
        for host in hosts {
            for port in ["", ":1", ":443", ":8443", ":65535"] {
                guard let origin = HubOrigin("https://\(host)\(port)") else { continue }
                valid += 1
                #expect(origin.url.absoluteString == origin.string)
                #expect(origin.url.host() == origin.host)
                #expect(origin.url.scheme == "https")
                #expect(origin.url.path.isEmpty)
                #expect(HubOrigin(url: origin.url) == origin)
            }
        }
        #expect(valid > 100)
    }

    @Test func aURLIsReadUnderTheSameRules() throws {
        func origin(_ text: String) throws -> HubOrigin? {
            HubOrigin(url: try #require(URL(string: text)))
        }
        #expect(try origin("https://Hub.Example.org:443/") == HubOrigin("https://hub.example.org"))
        #expect(try origin("https://hub.example.org/join#t=x") == nil)
        #expect(try origin("http://hub.example.org") == nil)
        #expect(try origin("https://hub.example.org%22x") == nil)
        #expect(try origin("https://127.0.0.1") == nil)
        #expect(try origin("https://[::1]/") == nil)
        #expect(try origin("https://xn--80ak6aa92e.com")?.host == "xn--80ak6aa92e.com")
    }

    // MARK: Coding

    @Test func itCodesAsItsString() throws {
        let origin = try #require(HubOrigin("https://Hub.Example.org:8443/"))
        let data = try JSONEncoder().encode([origin])
        #expect(String(decoding: data, as: UTF8.self) == #"["https:\/\/hub.example.org:8443"]"#)
        #expect(try JSONDecoder().decode([HubOrigin].self, from: data) == [origin])
    }

    @Test(arguments: [#"["https://hub.example.org%22x"]"#, #"["https://xn--80ak6aa92e.com/path"]"#, #"["https://127.0.0.1"]"#,
                      #"["http://hub.example.org"]"#, #"[""]"#])
    func aBadOriginDoesNotDecode(json: String) {
        #expect(throws: DecodingError.self) { try JSONDecoder().decode([HubOrigin].self, from: Data(json.utf8)) }
    }
}
