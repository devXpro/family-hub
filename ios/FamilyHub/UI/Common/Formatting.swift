import Foundation

/// Dates, times and joined subtitles in the app's language, for every tab (the web's `fmtDate`, `fmtRelative` and
/// `fmtDuration`).
enum AppFormat {
    /// «через 20 ч», «2 мин назад».
    static func relative(_ date: Date, now: Date = .now) -> String {
        relative(date, now: now, style: .short)
    }

    /// "in 20 hours", "2 minutes ago".
    static func relativeLong(_ date: Date, now: Date = .now) -> String {
        relative(date, now: now, style: .full)
    }

    private static func relative(_ date: Date, now: Date, style: RelativeDateTimeFormatter.UnitsStyle) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = style
        return formatter.localizedString(for: date, relativeTo: now)
    }

    static func day(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .omitted) }

    static func dateTime(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .shortened) }

    static func time(_ date: Date) -> String { date.formatted(date: .omitted, time: .shortened) }

    /// «23 ч 59 мин»: the time left, in hours and minutes.
    static func duration(_ seconds: TimeInterval) -> String {
        Duration.seconds(max(60, Int(seconds.rounded(.up)))).formatted(
            .units(allowed: [.hours, .minutes], width: .abbreviated, maximumUnitCount: 2))
    }

    /// A joined subtitle: the parts that exist, with the web's middle dot.
    static func join(_ parts: [String?]) -> String {
        parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }
}
