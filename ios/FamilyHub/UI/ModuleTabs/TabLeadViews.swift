import HubKit
import SwiftUI
import UIKit

// The leading slot of a module's rows and the tile of a row's page (the hub UX polish's SPEC §1.1, §2.1, §2.2): an
// emoji on a 42 pt tile, a monogram tinted in a palette colour, an object symbol in its tone on a neutral tile, or a
// status symbol drawn bare. Every size grows with Dynamic Type up to `tileFactor`.

extension Color {
    /// The web's `--label-2`: the meta line, the people's names and the «⋯» (asset `Label2`: 75 % of the light label's
    /// grey in light mode, the system secondary label in dark mode).
    static let label2 = Color("Label2")
}

extension PeoplePalette.Entry {
    /// A person's circle: `light` in light mode, the muted `darkSolid` in dark mode (a white initial on it).
    var solidColor: Color { Self.dynamic(light: light, dark: darkSolid) }

    /// A monogram's letters and, faint, its tile: `light` in light mode, `dark` in dark mode.
    var tintColor: Color { Self.dynamic(light: light, dark: dark) }

    private static func dynamic(light: UInt32, dark: UInt32) -> Color {
        Color(UIColor { traits in
            let hex = traits.userInterfaceStyle == .dark ? dark : light
            return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                           blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        })
    }
}

extension TabTone {
    /// A symbol's colour in a lead: neutral is the secondary label, accent the app's accent, the others the system
    /// status colours.
    var symbolColor: Color {
        switch self {
        case .neutral: Color(.secondaryLabel)
        case .accent: Color.accentColor
        case .success: Color(.systemGreen)
        case .warning: Color(.systemOrange)
        case .danger: Color.danger
        }
    }
}

/// The leading column of a section: how wide it is, from what its rows draw.
enum LeadColumn: Equatable {
    /// An emoji tile: 42 pt.
    case emoji
    /// A lead tile: 30 pt.
    case lead

    /// The column of a section's rows; nil when no row has a lead or an emoji.
    init?(_ section: TabScreen.Section) {
        if section.rows.contains(where: { $0.emoji != nil && $0.lead == nil }) {
            self = .emoji
        } else if section.hasLeadingColumn {
            self = .lead
        } else {
            return nil
        }
    }

    /// The side of the column at the default size.
    var side: CGFloat { self == .emoji ? 42 : 30 }
}

/// What a row's leading slot draws: its lead, else its emoji, else nothing (an empty slot of the column's width).
struct RowLead: View {
    let lead: TabLead.Drawable?
    let emoji: String?
    /// The row's id: a monogram's colour key when the lead names none.
    let rowID: String
    let column: LeadColumn
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
    @Environment(\.drawsBars) private var drawsBars

    var body: some View {
        let side = column.side * scale.tileFactor
        Group {
            if drawsBars, lead != nil || emoji != nil {
                let side = (lead == nil ? 42 : 30) * scale.tileFactor
                RoundedRectangle(cornerRadius: side / 4, style: .continuous).fill(Color(.systemFill))
                    .frame(width: side, height: side)
            } else if let lead {
                LeadTile(lead: lead, rowID: rowID, side: 30 * scale.tileFactor)
            } else if let emoji {
                Text(verbatim: emoji)
                    .font(.system(size: 26 * scale.tileFactor))
                    .frame(width: 42 * scale.tileFactor, height: 42 * scale.tileFactor)
                    .background(Color(.tertiarySystemFill),
                                in: .rect(cornerRadius: 10.5 * scale.tileFactor, style: .continuous))
            } else {
                Color.clear.frame(width: side, height: 1)
            }
        }
        .frame(width: side)
        // The tile overhangs the text block by 4 pt above and below, so a one-line row keeps the list's 52 pt.
        .padding(.vertical, -4 * scale.tileFactor)
        .accessibilityHidden(true)
    }
}

/// A lead at `side` points (30 in a row, 64 on a page): a monogram on its tinted tile, a symbol on the neutral tile,
/// or a status symbol bare.
struct LeadTile: View {
    let lead: TabLead.Drawable
    let rowID: String
    let side: CGFloat
    /// On a page the tile sits on the page's background, not on a card: it is drawn over the card's colour first, so
    /// it reads as the list's tile does.
    var onCard = true
    @Environment(\.colorScheme) private var scheme

    private var radius: CGFloat { side * (side >= 60 ? 16.0 / 64 : 7.5 / 30) }

    var body: some View {
        switch lead {
        case let .monogram(text, key):
            let entry = PeoplePalette.entries[PeoplePalette.index(for: key ?? rowID)]
            Text(verbatim: text)
                .font(.system(size: side * 0.5, weight: .semibold, design: .rounded))
                .foregroundStyle(entry.tintColor)
                .lineLimit(1)
                .minimumScaleFactor(0.5)
                .frame(width: side, height: side)
                .background { tile(entry.tintColor.opacity(scheme == .dark ? 0.22 : 0.16)) }
        case let .tinted(name, tint):
            // A file type (BC1): the glyph in its own colour on the neutral tile, whatever the lead's tone.
            Image(systemName: name)
                .font(.system(size: side * 0.5, weight: .medium))
                .foregroundStyle(Color.tint(tint))
                .frame(width: side, height: side)
                .background { tile(Color(.tertiarySystemFill)) }
        case let .symbol(name, tone, status):
            // A status is bare in a row; on a page (64 pt) it is a tile with the glyph in its tone, as the web draws it.
            if status, side < 60 {
                Image(systemName: name)
                    .font(.system(size: side * 0.7))
                    .foregroundStyle(tone.symbolColor)
                    .frame(width: side, height: side)
            } else {
                Image(systemName: status ? name.replacingOccurrences(of: ".fill", with: "") : name)
                    .font(.system(size: side * 0.5, weight: .medium))
                    .foregroundStyle(tone.symbolColor)
                    .frame(width: side, height: side)
                    .background { tile(Color(.tertiarySystemFill)) }
            }
        }
    }

    private func tile(_ fill: Color) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        return ZStack {
            if !onCard { shape.fill(Color(.secondarySystemGroupedBackground)) }
            shape.fill(fill)
        }
    }
}
