import Foundation

/// The checks LocalizationTests runs on a String Catalog (`.xcstrings`), as functions that return the problems they
/// find, so the tests can run them on the app's catalogues and on small broken ones.
enum CatalogueCheck {
    typealias Entries = [String: [String: Any]]

    /// CLDR plural categories of each language, as String Catalogs use them.
    static let pluralCategories: [String: Set<String>] = [
        "en": ["one", "other"], "de": ["one", "other"], "nl": ["one", "other"], "tr": ["one", "other"],
        "ru": ["one", "few", "many", "other"], "uk": ["one", "few", "many", "other"],
        "pl": ["one", "few", "many", "other"],
        "es": ["one", "many", "other"], "fr": ["one", "many", "other"], "it": ["one", "many", "other"],
        "pt-BR": ["one", "many", "other"], "ar": ["zero", "one", "two", "few", "many", "other"],
        "zh-Hans": ["other"], "zh-Hant": ["other"],
    ]

    /// The `strings` of a catalogue's JSON.
    static func entries(_ data: Data) throws -> Entries {
        let object = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        guard let strings = object?["strings"] as? Entries else { throw CocoaError(.fileReadCorruptFile) }
        return strings
    }

    /// One localization's string units: one for a plain string, one per variation (`plural.one`, `device.iphone`...).
    static func units(_ localization: Any?) -> [String: [String: Any]] {
        guard let localization = localization as? [String: Any] else { return [:] }
        if let unit = localization["stringUnit"] as? [String: Any] { return ["": unit] }
        let variations = localization["variations"] as? [String: [String: [String: Any]]] ?? [:]
        var units: [String: [String: Any]] = [:]
        for (kind, cases) in variations {
            for (name, value) in cases {
                units["\(kind).\(name)"] = value["stringUnit"] as? [String: Any] ?? [:]
            }
        }
        return units
    }

    /// Completeness: every entry to translate is translated in each `required` language. A language in `optional`
    /// may lack an entry, but what it has must be translated too. Stale entries are problems everywhere.
    static func completeness(_ entries: Entries, required: [String], optional: [String]) -> [String] {
        var problems: [String] = []
        for (key, entry) in entries {
            if entry["extractionState"] as? String == "stale" { problems.append("\(key): stale") }
            guard entry["shouldTranslate"] as? Bool != false else { continue }
            let localizations = entry["localizations"] as? [String: Any] ?? [:]
            for language in required + optional {
                let units = units(localizations[language])
                if units.isEmpty {
                    if required.contains(language) { problems.append("\(key) [\(language)]: missing") }
                    continue
                }
                for (name, unit) in units {
                    let state = unit["state"] as? String ?? "?"
                    let value = unit["value"] as? String ?? ""
                    if state != "translated" || value.isEmpty {
                        problems.append("\(key) [\(language)\(name.isEmpty ? "" : " \(name)")]: \(state)")
                    }
                }
            }
        }
        return problems.sorted()
    }

    /// Plurals: a language that varies an entry by plural has exactly its own CLDR categories.
    static func pluralForms(_ entries: Entries) -> [String] {
        var problems: [String] = []
        for (key, entry) in entries {
            let localizations = entry["localizations"] as? [String: Any] ?? [:]
            for (language, localization) in localizations {
                let variations = (localization as? [String: Any])?["variations"] as? [String: Any]
                guard let plural = variations?["plural"] as? [String: Any] else { continue }
                let expected = pluralCategories[language] ?? []
                if Set(plural.keys) != expected {
                    problems.append("\(key) [\(language)]: \(plural.keys.sorted()), expected \(expected.sorted())")
                }
            }
        }
        return problems.sorted()
    }

    /// Placeholders: a translation carries the source's format specifiers (`%@`, `%lld`, `%1$@`...), in any order.
    /// A plural form may leave the number out (Arabic's "two", a spelt-out "one"), but adds none of its own.
    static func placeholders(_ entries: Entries, sourceLanguage: String = "en") -> [String] {
        var problems: [String] = []
        for (key, entry) in entries {
            let localizations = entry["localizations"] as? [String: Any] ?? [:]
            let expected = sourceSpecifiers(key: key, localization: localizations[sourceLanguage])
            for (language, localization) in localizations where language != sourceLanguage {
                for (name, unit) in units(localization) {
                    let found = specifiers(unit["value"] as? String ?? "")
                    let fits = name.hasPrefix("plural.") ? found.isSubset(of: expected) : found == expected
                    if !fits {
                        problems.append("\(key) [\(language)\(name.isEmpty ? "" : " \(name)")]: \(found.sorted()), "
                            + "expected \(expected.sorted())")
                    }
                }
            }
        }
        return problems.sorted()
    }

    /// The specifiers a translation of an entry may carry. A plain English text gives its own; English with plural
    /// forms gives the union of its forms' (an explicit key says nothing about them); without an English text the key
    /// is the source.
    static func sourceSpecifiers(key: String, localization: Any?) -> Set<String> {
        let sourceUnits = units(localization)
        if let value = sourceUnits[""]?["value"] as? String { return specifiers(value) }
        let forms = sourceUnits.filter { $0.key.hasPrefix("plural.") }.compactMap { $0.value["value"] as? String }
        if !forms.isEmpty { return forms.reduce(into: Set<String>()) { $0.formUnion(specifiers($1)) } }
        return specifiers(key)
    }

    /// The format specifiers of a string, without their positions: `%1$@` and `%@` are the same `%@`. Each one is
    /// numbered by its occurrence, so "%@ %@" differs from "%@".
    static func specifiers(_ text: String) -> Set<String> {
        let pattern = /%(?:\d+\$)?[-+ #0']*\d*(?:\.\d+)?(ll|l|h|hh|q|z|t|j)?([@dDiuUxXoOfFeEgGcCsSpaA%])/
        var counts: [String: Int] = [:]
        for match in text.matches(of: pattern) where match.output.2 != "%" {
            let specifier = "%" + (match.output.1.map(String.init) ?? "") + String(match.output.2)
            counts[specifier, default: 0] += 1
        }
        return Set(counts.flatMap { specifier, count in (1...count).map { "\(specifier)#\($0)" } })
    }
}
