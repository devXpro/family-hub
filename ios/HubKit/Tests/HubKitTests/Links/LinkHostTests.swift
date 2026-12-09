import Foundation
@testable import HubKit
import Testing

/// The host shown before a module's link opens: ASCII only, an internationalized name as punycode.
@Suite("Link hosts")
struct LinkHostTests {
    static func url(_ s: String) throws -> URL { try #require(URL(string: s)) }

    @Test(arguments: [
        ("https://school.example.org/grades?x=1", "school.example.org"),
        ("HTTPS://School.Example.ORG/a", "school.example.org"),
        ("https://school.example.org:8443/a", "school.example.org"),
        ("https://xn--80ak6aa92e.com/", "xn--80ak6aa92e.com"),
        ("https://192.0.2.10/status", "192.0.2.10"),
    ])
    func anASCIIHostShowsAsItIs(link: String, host: String) throws {
        #expect(LinkHost.ascii(try Self.url(link)) == host)
    }

    /// A look-alike (a Cyrillic "а" in "example") and a whole Cyrillic name show as their punycode.
    @Test func anInternationalNameShowsAsPunycode() throws {
        let lookAlike = try #require(LinkHost.ascii(try Self.url("https://ex\u{0430}mple.com/login")))
        #expect(lookAlike.hasPrefix("xn--"))
        #expect(lookAlike != "example.com")
        #expect(lookAlike.utf8.allSatisfy { $0 < 0x80 })
        #expect(LinkHost.ascii(try Self.url("https://\u{043F}\u{0440}\u{0438}\u{043C}\u{0435}\u{0440}.\u{0440}\u{0444}/"))
                == "xn--e1afmkfd.xn--p1ai")
    }

    /// A percent-escaped host would show other letters than the browser visits; user info would pass for the host.
    @Test(arguments: [
        "https://ex%61mple.com/",
        "https://%D0%B0pple.com/",
        "https://alice@example.com/",
        "https://alice:pw@example.com/",
        "https:///path",
        "https:path",
    ])
    func aHostThatCannotShowInASCIIIsNone(link: String) throws {
        guard let url = URL(string: link) else { return } // refused already
        #expect(LinkHost.ascii(url) == nil, "\(link)")
    }

    @Test func theHubsOwnLinkIsItsOrigin() throws {
        let hub = try #require(HubOrigin("https://hub.example.com"))
        #expect(LinkHost.isOrigin(try Self.url("https://hub.example.com/s/school"), hub))
        #expect(LinkHost.isOrigin(try Self.url("https://HUB.example.com:443/"), hub))
        #expect(!LinkHost.isOrigin(try Self.url("https://hub.example.com:8443/"), hub))
        #expect(!LinkHost.isOrigin(try Self.url("https://hub.example.com.evil.example/"), hub))
        #expect(!LinkHost.isOrigin(try Self.url("https://school.example.com/"), hub))
        #expect(!LinkHost.isOrigin(try Self.url("http://hub.example.com/"), hub))
        let ported = try #require(HubOrigin("https://hub.example.com:8443"))
        #expect(LinkHost.isOrigin(try Self.url("https://hub.example.com:8443/a"), ported))
        #expect(!LinkHost.isOrigin(try Self.url("https://hub.example.com/a"), ported))
    }

    /// A tab row offers only a link whose host shows in ASCII.
    @Test func aTabRowWithAnEscapedHostHasNoLink() {
        #expect(TabRow(id: "r", title: "t", url: "https://ex%61mple.com/a").httpsURL == nil)
        #expect(TabRow(id: "r", title: "t", url: "https://example.com/a").httpsURL != nil)
    }
}
