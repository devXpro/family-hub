import Foundation
@testable import HubKit
import Testing

/// How a field is entered, by its type and autocomplete token (the general rules of UXF2, never one module's): dots
/// only for passwords, the prompt of an empty field, and the scheme an address gets before it is sealed or bound.
@Suite("Autocomplete rules: secure entry, prompts, addresses")
struct AutocompleteRulesTests {
    @Test func onlyPasswordsAndPlainSecretsAreEnteredAsDots() {
        for token in ["current-password", "new-password", "one-time-code"] {
            for type in [SetupFieldType.text, .secret, .sealed] {
                #expect(Autocomplete.isSecureEntry(type: type, autocomplete: token), "\(token) as \(type)")
            }
        }
        #expect(Autocomplete.isSecureEntry(type: .secret, autocomplete: nil))
        #expect(Autocomplete.isSecureEntry(type: .sealed, autocomplete: nil))
        #expect(Autocomplete.isSecureEntry(type: .sealed, autocomplete: "cc-number"), "an unknown token is no token")
        for token in ["username", "email", "tel", "url", "name", "given-name", "postal-code", "bday"] {
            #expect(!Autocomplete.isSecureEntry(type: .sealed, autocomplete: token), "a sealed \(token) is visible")
            #expect(!Autocomplete.isSecureEntry(type: .secret, autocomplete: token))
        }
        #expect(!Autocomplete.isSecureEntry(type: .text, autocomplete: nil))
        #expect(!Autocomplete.isSecureEntry(type: .text, autocomplete: "username"))
        #expect(!Autocomplete.isSecureEntry(type: .datetime, autocomplete: nil))
    }

    @Test func anEmptyFieldPromptsByItsToken() {
        for token in ["username", "email", "tel", "current-password", "new-password"] {
            #expect(Autocomplete.prompt(for: token) == .passwords, "\(token)")
        }
        #expect(Autocomplete.prompt(for: "url") == .url)
        #expect(Autocomplete.prompt(for: nil) == nil)
        for token in ["name", "one-time-code", "postal-code", "nonsense"] {
            #expect(Autocomplete.prompt(for: token) == nil, "\(token)")
        }
    }

    @Test func anAddressWithoutASchemeGetsHttps() {
        func url(_ value: String, _ type: SetupFieldType = .text) -> String {
            Autocomplete.normalized(value, type: type, autocomplete: "url")
        }
        #expect(url("ipko.pl") == "https://ipko.pl")
        #expect(url("  ipko.pl/login ") == "https://ipko.pl/login", "trimmed")
        #expect(url("localhost:8080") == "https://localhost:8080")
        #expect(url("www.example.com?a=b://c") == "https://www.example.com?a=b://c", "a :// later is no scheme")
        #expect(url("https://ipko.pl") == "https://ipko.pl")
        #expect(url(" http://example.com ") == "http://example.com", "the module judges the scheme")
        #expect(url("ftp://example.com") == "ftp://example.com")
        #expect(url("git+ssh://example.com") == "git+ssh://example.com")
        #expect(url("1http://example.com") == "https://1http://example.com", "a scheme starts with a letter")
        #expect(url("") == "" && url("   ") == "   ", "nothing typed stays nothing")
        #expect(url("ipko.pl", .sealed) == "https://ipko.pl", "a sealed address too, before it is sealed")
    }

    @Test func otherFieldsAreLeftAlone() {
        #expect(Autocomplete.normalized("ipko.pl", type: .text, autocomplete: nil) == "ipko.pl")
        #expect(Autocomplete.normalized("ipko.pl", type: .text, autocomplete: "name") == "ipko.pl")
        #expect(Autocomplete.normalized(" bella ", type: .sealed, autocomplete: "username") == " bella ")
        #expect(Autocomplete.normalized("2026-12-12T09:00:00+01:00", type: .datetime, autocomplete: "url")
            == "2026-12-12T09:00:00+01:00")
    }
}
