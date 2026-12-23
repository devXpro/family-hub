import HubKit
import SwiftUI

// A row's meta line (R3, R4, P3): the detail, then the subtitle split at every « · », then the badge. A line breaks
// only between parts, and the «·» before a part that starts a line is not drawn: never a «·» at a line's start. A part
// stays whole unless it alone is wider than the line, then it wraps at spaces. The badge never shrinks: when it does
// not fit after the text on its line it moves whole to the next line. An ordinary line takes at most `maxLines` lines,
// its last one cut with an ellipsis; a status or error line (nil) wraps in full and never hyphenates (R5).

/// One part of a meta line.
enum MetaPart: Equatable {
    /// A row's detail: medium, tabular figures.
    case detail(String)
    case text(String)
    case badge(TabScreen.Badge)

    /// The parts of a row: the detail, each « · » part of the subtitle, the badge.
    static func of(detail: String?, subtitle: String?, badge: TabScreen.Badge?) -> [MetaPart] {
        var parts: [MetaPart] = []
        if let detail { parts.append(.detail(detail)) }
        if let subtitle {
            parts += subtitle.components(separatedBy: " · ").filter { !$0.isEmpty }.map { .text($0) }
        }
        if let badge { parts.append(.badge(badge)) }
        return parts
    }
}

/// The meta line as a flow. Its text style and colour come from the environment (the row sets them).
struct MetaLine: View {
    let parts: [MetaPart]
    /// The most lines an ordinary meta line takes; nil: every line (R5).
    var maxLines: Int? = 3

    var body: some View {
        MetaFlowLayout(roles: roles, maxLines: maxLines) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                switch item {
                case .detail(let s):
                    Text(verbatim: s).fontWeight(.medium).monospacedDigit()
                case .text(let s):
                    Text(verbatim: s)
                case .separator:
                    // Its own size when measured; clipped to nothing when the flow drops it at a line's start.
                    Text(verbatim: "·")
                        .foregroundStyle(Color(.tertiaryLabel))
                        .fixedSize()
                        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
                        .clipped()
                        .accessibilityHidden(true)
                case .badge(let badge):
                    TabBadgeView(badge: badge)
                }
            }
        }
    }

    private enum Item { case detail(String), text(String), separator, badge(TabScreen.Badge) }

    /// The parts with a «·» before every word part that follows another word part.
    private var items: [Item] {
        var out: [Item] = []
        var afterWords = false
        for part in parts {
            switch part {
            case .detail(let s):
                if afterWords { out.append(.separator) }
                out.append(.detail(s))
                afterWords = true
            case .text(let s):
                if afterWords { out.append(.separator) }
                out.append(.text(s))
                afterWords = true
            case .badge(let b):
                out.append(.badge(b))
                afterWords = false
            }
        }
        return out
    }

    private var roles: [MetaFlowLayout.Role] {
        items.map {
            switch $0 {
            case .separator: .separator
            case .badge: .badge
            default: .words
            }
        }
    }
}

/// The flow behind `MetaLine`: a «·» travels with the part after it, and is placed at no size at a line's start; words
/// that do not fit go to the next line whole; a badge follows with a 6 pt gap, or opens the next line.
struct MetaFlowLayout: Layout {
    enum Role: Equatable { case words, separator, badge }

    let roles: [Role]
    var maxLines: Int?
    /// The gap around a «·» (a space of the subheadline).
    var spacing: CGFloat = 4
    var badgeSpacing: CGFloat = 6
    var lineSpacing: CGFloat = 2

    struct Placed {
        var index: Int
        var origin: CGPoint
        var size: CGSize
        var hidden: Bool
        var line: Int
    }

    struct Arrangement {
        var placed: [Placed]
        var size: CGSize
    }

    func arrange(_ width: CGFloat, _ subviews: Subviews) -> Arrangement {
        var placed: [Placed] = []
        var x: CGFloat = 0, y: CGFloat = 0, lineHeight: CGFloat = 0, widest: CGFloat = 0
        var line = 0
        func newLine() {
            y += lineHeight + lineSpacing
            x = 0
            lineHeight = 0
            line += 1
        }
        func fitted(_ i: Int) -> CGSize {
            let ideal = subviews[i].sizeThatFits(.unspecified)
            guard ideal.width > width, roles[i] == .words else { return ideal }
            return subviews[i].sizeThatFits(ProposedViewSize(width: width, height: nil))
        }
        var i = 0
        while i < subviews.count {
            if roles[i] == .separator, i + 1 < subviews.count {
                let sep = subviews[i].sizeThatFits(.unspecified)
                let part = fitted(i + 1)
                let need = spacing + sep.width + spacing + part.width
                if x > 0, x + need <= width + 0.5 {
                    placed.append(Placed(index: i, origin: CGPoint(x: x + spacing, y: y), size: sep, hidden: false,
                                         line: line))
                    placed.append(Placed(index: i + 1, origin: CGPoint(x: x + spacing + sep.width + spacing, y: y),
                                         size: part, hidden: false, line: line))
                    x += need
                    lineHeight = max(lineHeight, sep.height, part.height)
                } else {
                    if x > 0 { newLine() }
                    placed.append(Placed(index: i, origin: .zero, size: .zero, hidden: true, line: line))
                    placed.append(Placed(index: i + 1, origin: CGPoint(x: 0, y: y), size: part, hidden: false,
                                         line: line))
                    x = part.width
                    lineHeight = max(lineHeight, part.height)
                }
                widest = max(widest, x)
                i += 2
                continue
            }
            let size = fitted(i)
            let gap = x > 0 ? (roles[i] == .badge ? badgeSpacing : spacing) : 0
            if x > 0, x + gap + size.width > width + 0.5 { newLine() }
            let start = x > 0 ? x + gap : 0
            placed.append(Placed(index: i, origin: CGPoint(x: start, y: y), size: size, hidden: false, line: line))
            x = start + size.width
            lineHeight = max(lineHeight, size.height)
            widest = max(widest, x)
            i += 1
        }
        var arrangement = Arrangement(placed: placed, size: CGSize(width: min(widest, width), height: y + lineHeight))
        if let maxLines { cut(&arrangement, maxLines: maxLines, width: width, subviews) }
        return arrangement
    }

    /// Keeps the first `maxLines` lines: what starts below them is hidden, and the last shown line's last words are
    /// given the rest of the line and the height of one line, so they end with an ellipsis.
    private func cut(_ a: inout Arrangement, maxLines: Int, width: CGFloat, _ subviews: Subviews) {
        guard let first = a.placed.first(where: { !$0.hidden }) else { return }
        let lineHeight = subviews[first.index].sizeThatFits(ProposedViewSize(width: 10_000, height: nil)).height
        guard lineHeight > 0 else { return }
        let limit = CGFloat(maxLines) * lineHeight + CGFloat(maxLines - 1) * lineSpacing
        guard a.size.height > limit + 0.5 else { return }
        var cutAny = false
        var lastShown: Int?
        for k in a.placed.indices {
            let p = a.placed[k]
            if p.origin.y >= limit - 0.5 {
                a.placed[k].hidden = true
                cutAny = true
            } else if !p.hidden {
                if p.origin.y + p.size.height > limit + 0.5 {
                    a.placed[k].size.height = limit - p.origin.y
                    cutAny = true
                }
                lastShown = k
            }
        }
        // The last shown words take the line's rest, so the ellipsis shows where the line is cut.
        if cutAny, let k = lastShown, roles[a.placed[k].index] == .words {
            a.placed[k].size.width = max(a.placed[k].size.width, width - a.placed[k].origin.x)
        }
        a.size.height = limit
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        arrange(proposal.width ?? .infinity, subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let a = arrange(bounds.width, subviews)
        // Each line's items centre on the line's height (a badge is a little taller than the words).
        var lineHeights: [Int: CGFloat] = [:]
        for p in a.placed where !p.hidden { lineHeights[p.line] = max(lineHeights[p.line] ?? 0, p.size.height) }
        for p in a.placed {
            guard !p.hidden else {
                // Placed inside the flow at no size, so it draws nothing (a view parked outside would stretch the row).
                subviews[p.index].place(at: CGPoint(x: bounds.minX, y: bounds.minY), anchor: .topLeading,
                                        proposal: .zero)
                continue
            }
            let lh = lineHeights[p.line] ?? p.size.height
            let dy = p.size.height < lh && roles[p.index] != .words ? (lh - p.size.height) / 2 : 0
            subviews[p.index].place(at: CGPoint(x: bounds.minX + p.origin.x, y: bounds.minY + p.origin.y + dy),
                                    anchor: .topLeading, proposal: ProposedViewSize(p.size))
        }
    }
}
