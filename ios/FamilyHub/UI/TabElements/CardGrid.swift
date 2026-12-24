import SwiftUI

// The one card grid of the hub's own cards (FIXES-polish P1–P3, R5 §2), for cards whose rows mix tiles, avatars,
// glyphs, switches and badges (the tunnel card):
// - a card is one container: one list row whose sub-rows draw their own separators, so no seam of the list's
//   background shows between two of them;
// - columns from the card's left edge x0: the leading column x0+16…46 (tiles and avatars 30, glyphs 20, centred on
//   x0+31), the text at x0+58 (x0+16 in a card without a leading column), the trailing elements on one right edge 16
//   from the card's right edge;
// - separators: one inset per card (58 with a leading column, else 16) to 16 from the right edge, 1 pt, over the last
//   point of the row above, as the list's own;
// - vertical: up to three lines the leading and trailing elements centre on the text block, which yields to the
//   trailing element; from four lines on both sit on the title line and only the title line yields;
// - heights are the app's own list rows: 15 pt over and under the text and a 30 pt tile, at least 52, whole points.

enum CardGridMetrics {
    static let leadingColumn: CGFloat = 16
    static let leadingWidth: CGFloat = 30
    static let text: CGFloat = 58
    static let edge: CGFloat = 16
    static let gap: CGFloat = 12
    static let pad: CGFloat = 15
    static let minHeight: CGFloat = 52
    static let lineGap: CGFloat = 2
    /// The text block's height up to which the leading and trailing elements centre on it (three lines).
    static let centredUpTo: CGFloat = 66
}

/// One row of a card on the grid. Subviews, in order: the leading element (if `leading`), the title, the lines under
/// it (if `detail`), the trailing element (if `trailing`).
struct CardGridRow: Layout {
    var leading: Bool
    var detail: Bool
    var trailing: Bool
    /// The card has a leading column (text at 58) even where this row has no leading element.
    var column = true
    /// From four lines on, the leading and trailing elements move to the title line. A switch row with a description
    /// keeps them centred however long it runs.
    var titleLineFromFour = true
    /// A one-line row whose trailing value is text: the value sits on the title's baseline.
    var trailingOnBaseline = false

    private var textX: CGFloat { column ? CardGridMetrics.text : CardGridMetrics.edge }

    private func parts(_ subviews: Subviews) -> (lead: LayoutSubview?, title: LayoutSubview, detail: LayoutSubview?,
                                                 trail: LayoutSubview?) {
        var i = 0
        let lead = leading ? subviews[i] : nil
        if leading { i += 1 }
        let title = subviews[i]
        i += 1
        let det = detail ? subviews[i] : nil
        if detail { i += 1 }
        let trail = trailing ? subviews[i] : nil
        return (lead, title, det, trail)
    }

    private struct Measure {
        var titleSize: CGSize
        var detailSize: CGSize
        var detailWidth: CGFloat
        var trailSize: CGSize
        var leadSize: CGSize
        var textHeight: CGFloat
        var onTitleLine: Bool
        var height: CGFloat
    }

    private func measure(_ width: CGFloat, _ subviews: Subviews) -> Measure {
        let p = parts(subviews)
        let full = width - textX - CardGridMetrics.edge
        var trailSize = p.trail?.sizeThatFits(.unspecified) ?? .zero
        if let trail = p.trail {
            // A value too long for the row gives way to a one-line title: it is offered what the title leaves (never
            // under 40 % of the row) and truncates there.
            let titleWidth = p.title.sizeThatFits(.unspecified).width
            if titleWidth + CardGridMetrics.gap + trailSize.width > full {
                let room = max(full - titleWidth - CardGridMetrics.gap, full * 0.4)
                trailSize = trail.sizeThatFits(ProposedViewSize(width: min(room, trailSize.width), height: nil))
            }
        }
        let leadSize = p.lead?.sizeThatFits(.unspecified) ?? .zero
        let yielded = full - (p.trail == nil ? 0 : trailSize.width + CardGridMetrics.gap)
        let titleSize = p.title.sizeThatFits(ProposedViewSize(width: max(yielded, 10), height: nil))
        var detailWidth = yielded
        var detailSize = p.detail?.sizeThatFits(ProposedViewSize(width: max(yielded, 10), height: nil)) ?? .zero
        var textHeight = titleSize.height + (p.detail == nil ? 0 : CardGridMetrics.lineGap + detailSize.height)
        let onTitleLine = titleLineFromFour && textHeight > CardGridMetrics.centredUpTo
        if onTitleLine, p.detail != nil, p.trail != nil {
            detailWidth = full
            detailSize = p.detail?.sizeThatFits(ProposedViewSize(width: full, height: nil)) ?? .zero
            textHeight = titleSize.height + CardGridMetrics.lineGap + detailSize.height
        }
        let pad = CardGridMetrics.pad
        let height = max(textHeight + 2 * pad, leadSize.height + 2 * pad, CardGridMetrics.minHeight,
                         trailSize.height + 2 * 4).rounded(.up)
        return Measure(titleSize: titleSize, detailSize: detailSize, detailWidth: detailWidth, trailSize: trailSize,
                       leadSize: leadSize, textHeight: textHeight, onTitleLine: onTitleLine, height: height)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        // A list asks with no width (or a tiny one) before it lays the cell out: answer for a card of 370 pt then.
        let width = max(proposal.width ?? 370, 200)
        return CGSize(width: width, height: measure(width, subviews).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let p = parts(subviews)
        let m = measure(bounds.width, subviews)
        let textTop = bounds.minY + ((m.height - m.textHeight) / 2 * 3).rounded() / 3
        p.title.place(at: CGPoint(x: bounds.minX + textX, y: textTop), anchor: .topLeading,
                      proposal: ProposedViewSize(width: m.titleSize.width, height: m.titleSize.height))
        p.detail?.place(at: CGPoint(x: bounds.minX + textX, y: textTop + m.titleSize.height + CardGridMetrics.lineGap),
                        anchor: .topLeading,
                        proposal: ProposedViewSize(width: m.detailWidth, height: m.detailSize.height))
        let centreY = m.onTitleLine
            ? textTop + min(m.titleSize.height, 22) / 2
            : textTop + m.textHeight / 2
        p.lead?.place(at: CGPoint(x: bounds.minX + CardGridMetrics.leadingColumn + CardGridMetrics.leadingWidth / 2,
                                  y: centreY),
                      anchor: .center, proposal: ProposedViewSize(m.leadSize))
        guard let trail = p.trail else { return }
        if trailingOnBaseline, p.detail == nil {
            let titleBaseline = p.title.dimensions(in: ProposedViewSize(m.titleSize))[.firstTextBaseline]
            let trailBaseline = trail.dimensions(in: ProposedViewSize(m.trailSize))[.firstTextBaseline]
            trail.place(at: CGPoint(x: bounds.maxX - CardGridMetrics.edge, y: textTop + titleBaseline - trailBaseline),
                        anchor: .topTrailing, proposal: ProposedViewSize(m.trailSize))
        } else {
            trail.place(at: CGPoint(x: bounds.maxX - CardGridMetrics.edge, y: centreY), anchor: .trailing,
                        proposal: ProposedViewSize(m.trailSize))
        }
    }
}

/// A card's separator: from the card's inset (58 with a leading column, else 16) to 16 from its right edge, 1 pt. It
/// takes no height: it lies over the last point of the row above.
struct CardSeparator: View {
    var column = true

    var body: some View {
        Rectangle()
            .fill(Color(.separator))
            .frame(height: 1)
            .padding(.leading, column ? CardGridMetrics.text : CardGridMetrics.edge)
            .padding(.trailing, CardGridMetrics.edge)
            .frame(height: 0, alignment: .bottom)
            .accessibilityHidden(true)
    }
}

extension View {
    /// The card as one container: the list row's insets go, the card's rows place themselves on the grid.
    func cardContainer() -> some View {
        listRowInsets(EdgeInsets(top: 0, leading: 0, bottom: 0, trailing: 0))
    }

    /// A card's switch: no label, its own size, its track's right edge on the card's trailing edge (the system switch
    /// draws 2 pt past its frame).
    func cardSwitch() -> some View {
        labelsHidden().fixedSize().padding(.trailing, 2)
    }

    /// A section header right under a footnote: 27 pt from the footnote (R5 §5), not the list's 21.
    func headerAfterFootnote(_ on: Bool = true) -> some View {
        padding(.top, on ? 16.0 / 3 : 0)
    }
}
