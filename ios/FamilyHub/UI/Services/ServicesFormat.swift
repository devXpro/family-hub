import Foundation

/// Names, dates and times in the app's language, as the web's `lib/format.ts` writes them.
enum ServicesFormat {
    /// The app's UI language ("ru", "en", ...): the one its strings resolve in. Module texts from the manifests are
    /// picked by it (`LocalizedText.text`).
    static var language: String {
        let preferred = Bundle.main.preferredLocalizations.first ?? "en"
        return Locale(identifier: preferred).language.languageCode?.identifier ?? "en"
    }

    /// The locale the app's words are in: its language, and the region the person set.
    static var locale: Locale {
        var components = Locale.Components(locale: .current)
        components.languageComponents = Locale.Language.Components(identifier: Bundle.main.preferredLocalizations.first ?? "en")
        return Locale(components: components)
    }

    /// A name in the language's quotation marks: «ёлочки», “curly” (the web's `quote`).
    static func quote(_ text: String, locale: Locale = locale) -> String {
        let open = locale.quotationBeginDelimiter ?? "“"
        let close = locale.quotationEndDelimiter ?? "”"
        return open + text + close
    }

    /// A day and month, with the year only when it is not this year's ("3 December", "3 December 2025").
    static func date(_ date: Date, now: Date = Date(), locale: Locale = locale) -> String {
        var calendar = Calendar.current
        calendar.locale = locale
        var style = Date.FormatStyle(date: .omitted, time: .omitted, locale: locale, calendar: calendar).day().month(.wide)
        if calendar.component(.year, from: date) != calendar.component(.year, from: now) {
            style = style.year()
        }
        return date.formatted(style)
    }

    /// "now", "2 min. ago", "yesterday", "in 20 hr." within 7 days, then the date (the web's `fmtRelative`).
    static func relative(_ date: Date, now: Date = Date(), locale: Locale = locale) -> String {
        let diff = date.timeIntervalSince(now)
        let abs = Swift.abs(diff)
        let formatter = RelativeDateTimeFormatter()
        formatter.locale = locale
        formatter.unitsStyle = .short
        formatter.dateTimeStyle = .named
        if abs < 45 { return formatter.localizedString(from: DateComponents(second: 0)) }
        if abs < 3600 { return formatter.localizedString(from: DateComponents(minute: Int((diff / 60).rounded()))) }
        if abs < 86400 { return formatter.localizedString(from: DateComponents(hour: Int((diff / 3600).rounded()))) }
        if abs < 7 * 86400 {
            var calendar = Calendar.current
            calendar.locale = locale
            let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now),
                                               to: calendar.startOfDay(for: date)).day ?? 0
            return formatter.localizedString(from: DateComponents(day: days))
        }
        return self.date(date, now: now, locale: locale)
    }
}
