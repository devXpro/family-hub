import Foundation
import Testing
@testable import FamilyHub

/// The 14 languages of the app: the catalogues declare them all, English and Russian are complete, and every
/// translation that exists is finished, has its language's plural forms and keeps the source's placeholders.
@Suite("Localization")
struct LocalizationTests {
    /// Every language besides English, the source.
    static let languages = ["ru", "uk", "de", "pl", "es", "fr", "it", "pt-BR", "nl", "tr", "ar", "zh-Hans", "zh-Hant"]

    /// All 14 languages are complete: English is the source, and every other language must have every string.
    static let requiredLanguages = languages

    static let optionalLanguages: [String] = []

    /// Tables still waiting for their translations: every language is optional there (what a language has must be
    /// finished). `DemoContent`, the demo family's own words, is English only until its translator fills it; then it
    /// leaves this list.
    static let pendingTables: Set<String> = ["DemoContent"]

    /// The folder of the source catalogues, in the repository: the app bundle holds only the compiled tables.
    static let resources = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .appending(path: "FamilyHub/Resources")

    /// Every string table of the app: each `*.xcstrings` in Resources (`Localizable`, `InfoPlist`, and a table per
    /// tab, so the tabs' work never touches one file), checked by the same rules.
    static let tables: [String] = {
        let names = (try? FileManager.default.contentsOfDirectory(atPath: resources.path(percentEncoded: false))) ?? []
        return names.filter { $0.hasSuffix(".xcstrings") }.map { String($0.dropLast(".xcstrings".count)) }.sorted()
    }()

    /// A source catalogue, read from the repository.
    static func catalogue(_ name: String) throws -> CatalogueCheck.Entries {
        try CatalogueCheck.entries(Data(contentsOf: resources.appending(path: "\(name).xcstrings")))
    }

    /// The folder walk finds the tables at all, so a wrong path never checks nothing.
    @Test func theTablesAreFound() {
        #expect(Self.tables.contains("Localizable") && Self.tables.contains("InfoPlist"), "\(Self.tables)")
    }

    // MARK: The app's catalogues

    @Test(arguments: tables)
    func everyStringIsTranslated(table: String) throws {
        let strings = try Self.catalogue(table)
        #expect(!strings.isEmpty)
        let pending = Self.pendingTables.contains(table)
        let problems = CatalogueCheck.completeness(strings, required: pending ? [] : Self.requiredLanguages,
                                                   optional: pending ? Self.languages : Self.optionalLanguages)
        #expect(problems.isEmpty, "\(problems.count) problems: \(problems.prefix(20))")
    }

    @Test(arguments: tables)
    func pluralFormsFollowEachLanguage(table: String) throws {
        let problems = CatalogueCheck.pluralForms(try Self.catalogue(table))
        #expect(problems.isEmpty, "\(problems)")
    }

    @Test(arguments: tables)
    func translationsKeepTheirPlaceholders(table: String) throws {
        let problems = CatalogueCheck.placeholders(try Self.catalogue(table))
        #expect(problems.isEmpty, "\(problems)")
    }

    /// The display name declares all 14 languages (each gets its `.lproj`, so iOS offers the app in it) and stays
    /// "Family Hub" in every one of them.
    @Test func theDisplayNameIsFamilyHubInEveryLanguage() throws {
        let entry = try #require(try Self.catalogue("InfoPlist")["CFBundleDisplayName"])
        let localizations = try #require(entry["localizations"] as? [String: Any])
        #expect(Set(localizations.keys) == Set(["en"] + Self.languages))
        for language in ["en"] + Self.languages {
            let value = CatalogueCheck.units(localizations[language])[""]?["value"] as? String
            #expect(value == "Family Hub", "\(language)")
        }
        #expect(Bundle.main.object(forInfoDictionaryKey: "CFBundleDisplayName") as? String == "Family Hub")
    }

    @Test func theAppBundleHasEveryLanguage() {
        let bundled = Set(Bundle.main.localizations)
        #expect(bundled.isSuperset(of: ["en"] + Self.languages), "\(bundled.sorted())")
    }

    @Test func usageStringsAreWritten() throws {
        let strings = try Self.catalogue("InfoPlist")
        for key in ["NSFaceIDUsageDescription", "NSCameraUsageDescription"] {
            let localizations = try #require(strings[key]?["localizations"] as? [String: Any], "\(key)")
            for language in ["en"] + Self.languages {
                let value = CatalogueCheck.units(localizations[language])[""]?["value"] as? String ?? ""
                #expect(!value.isEmpty, "\(key) [\(language)]")
            }
            // The catalogue's English matches the Info.plist's own text, which iOS shows without a translation.
            let english = CatalogueCheck.units(localizations["en"])[""]?["value"] as? String
            #expect(Bundle.main.object(forInfoDictionaryKey: key) as? String == english, "\(key)")
        }
    }

    @Test func russianResolvesAtRuntime() {
        var resource = L.loginButton
        resource.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: resource) == "Войти")
        resource.locale = Locale(identifier: "de_DE")
        #expect(String(localized: resource) == "Anmelden")
        resource.locale = Locale(identifier: "en_US")
        #expect(String(localized: resource) == "Sign in")
        var placeholder = L.linkHub("https://hub.example.org")
        placeholder.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: placeholder) == "Хаб https://hub.example.org")
    }

    /// Every key of the app's own words has its English text and a comment for the translator.
    @Test func everyKeyHasEnglishAndAComment() throws {
        let strings = try Self.catalogue("Localizable")
        for (key, entry) in strings {
            let english = CatalogueCheck.units((entry["localizations"] as? [String: Any])?["en"])[""]?["value"] as? String
            #expect(!(english ?? "").isEmpty, "\(key): no English")
            #expect(!(entry["comment"] as? String ?? "").isEmpty, "\(key): no comment")
        }
    }

    // MARK: The watch app's own Localizable

    /// The watch app's `Localizable` (FamilyHubWatch/Localizable.xcstrings): only the alerts' fallback words, which the
    /// system looks up in the watch app's bundle when its extension cannot open a push.
    static let watchLocalizable = resources.deletingLastPathComponent().deletingLastPathComponent()
        .appending(path: "FamilyHubWatch/Localizable.xcstrings")

    @Test func theWatchsFallbackWordsAreTheIPhones() throws {
        let watch = try CatalogueCheck.entries(Data(contentsOf: Self.watchLocalizable))
        let phone = try Self.catalogue("Localizable")
        #expect(Set(watch.keys) == ["PUSH_TITLE", "PUSH_BODY"])
        #expect(CatalogueCheck.completeness(watch, required: Self.requiredLanguages, optional: []).isEmpty)
        for key in ["PUSH_TITLE", "PUSH_BODY"] {
            let mine = try #require(watch[key]?["localizations"] as? [String: Any])
            let theirs = try #require(phone[key]?["localizations"] as? [String: Any])
            for language in ["en"] + Self.languages {
                let a = CatalogueCheck.units(mine[language])[""]?["value"] as? String
                let b = CatalogueCheck.units(theirs[language])[""]?["value"] as? String
                #expect(a != nil && a == b, "\(key) [\(language)]: \(a ?? "-") vs \(b ?? "-")")
            }
        }
    }

    // MARK: The checks themselves, on small broken catalogues

    static func fixture(_ json: String) throws -> CatalogueCheck.Entries {
        try CatalogueCheck.entries(Data(json.utf8))
    }

    static func plain(_ value: String, state: String = "translated") -> String {
        #"{ "stringUnit" : { "state" : "\#(state)", "value" : "\#(value)" } }"#
    }

    @Test func completenessCatchesMissingAndUnfinishedStrings() throws {
        let strings = try Self.fixture(#"""
        { "strings" : {
            "Hello" : { "localizations" : { "ru" : \#(Self.plain("Привет")), "de" : \#(Self.plain("Hallo", state: "new")) } },
            "Bye" : { "localizations" : { } },
            "Old" : { "extractionState" : "stale", "localizations" : { "ru" : \#(Self.plain("Старое")) } },
            "Brand" : { "shouldTranslate" : false }
        } }
        """#)
        #expect(CatalogueCheck.completeness(strings, required: ["ru"], optional: ["de", "pl"])
            == ["Bye [ru]: missing", "Hello [de]: new", "Old: stale"])
        #expect(CatalogueCheck.completeness(strings, required: ["ru", "pl"], optional: [])
            == ["Bye [pl]: missing", "Bye [ru]: missing", "Hello [pl]: missing", "Old [pl]: missing", "Old: stale"])
    }

    @Test func pluralCheckWantsEachLanguagesCategories() throws {
        let strings = try Self.fixture(#"""
        { "strings" : { "%lld days" : { "localizations" : {
            "ru" : { "variations" : { "plural" : {
                "one" : \#(Self.plain("%lld день")), "few" : \#(Self.plain("%lld дня")), "other" : \#(Self.plain("%lld дней"))
            } } },
            "de" : { "variations" : { "plural" : {
                "one" : \#(Self.plain("%lld Tag")), "other" : \#(Self.plain("%lld Tage"))
            } } }
        } } } }
        """#)
        #expect(CatalogueCheck.pluralForms(strings)
            == [#"%lld days [ru]: ["few", "one", "other"], expected ["few", "many", "one", "other"]"#])
    }

    @Test func placeholderCheckComparesWithTheSource() throws {
        let strings = try Self.fixture(#"""
        { "strings" : {
            "%@ joined %@" : { "localizations" : {
                "ru" : \#(Self.plain("%2$@ — новый участник %1$@")),
                "de" : \#(Self.plain("%@ ist beigetreten"))
            } },
            "%lld days" : { "localizations" : { "ar" : { "variations" : { "plural" : {
                "two" : \#(Self.plain("يومان")), "other" : \#(Self.plain("%lld يوم %@"))
            } } } } },
            "100%% sure" : { "localizations" : { "ru" : \#(Self.plain("Уверен на 100%%")) } }
        } }
        """#)
        #expect(CatalogueCheck.placeholders(strings) == [
            #"%@ joined %@ [de]: ["%@#1"], expected ["%@#1", "%@#2"]"#,
            #"%lld days [ar plural.other]: ["%@#1", "%lld#1"], expected ["%lld#1"]"#,
        ])
    }

    /// A plural entry may have an explicit key: the source's placeholders are those of English's own plural forms.
    @Test func placeholderCheckReadsEnglishPluralForms() throws {
        let strings = try Self.fixture(#"""
        { "strings" : { "module.days" : { "localizations" : {
            "en" : { "variations" : { "plural" : {
                "one" : \#(Self.plain("%lld day")), "other" : \#(Self.plain("%lld days"))
            } } },
            "ru" : { "variations" : { "plural" : {
                "one" : \#(Self.plain("%lld день")), "few" : \#(Self.plain("%lld дня")),
                "many" : \#(Self.plain("%lld дней")), "other" : \#(Self.plain("%lld дня %@"))
            } } },
            "de" : \#(Self.plain("%lld Tage"))
        } } } }
        """#)
        #expect(CatalogueCheck.placeholders(strings) == [#"module.days [ru plural.other]: ["%@#1", "%lld#1"], expected ["%lld#1"]"#])
    }
}
