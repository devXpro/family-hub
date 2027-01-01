import HubKit
import SwiftUI

// The skeletons of «Screen = one frame» (the owner's pick 31.12: variant A, still bars, `mockups/01`–`03`): the screen's
// own containers and sizes, with each text a still rounded bar in the system fill, no shimmer. They show after 150 ms
// and stay at least 300 ms (`LoadingGate`, `RowPageModel`).

/// A text's place: a still bar, 12 pt tall, fully rounded.
struct SkeletonBar: View {
    var width: CGFloat
    var height: CGFloat = 12

    var body: some View {
        Capsule().fill(Color(.systemFill)).frame(width: width, height: height)
    }
}

/// Draws a text's lines as still bars in their own place: the room the text takes, none of its words.
struct SkeletonLines: TextRenderer {
    func draw(layout: Text.Layout, in context: inout GraphicsContext) {
        for line in layout {
            let bounds = line.typographicBounds.rect
            let bar = CGRect(x: bounds.minX, y: bounds.midY - 6, width: bounds.width, height: 12)
            context.fill(Capsule().path(in: bar), with: .color(Color(.systemFill)))
        }
    }
}

extension View {
    /// The texts inside drawn as still bars while `on` (`SkeletonLines`).
    @ViewBuilder func skeletonLines(_ on: Bool) -> some View {
        if on { textRenderer(SkeletonLines()) } else { self }
    }
}

/// Bar widths that vary from line to line, the same on every draw.
enum SkeletonWidths {
    static func title(_ i: Int) -> CGFloat { [150, 168, 124, 144, 112][i % 5] }
    static func meta(_ i: Int) -> CGFloat { [44, 216, 132, 0, 148][i % 5] }
    static func header(_ i: Int) -> CGFloat { [86, 58, 102][i % 3] }
}

/// A module tab's list before its first document (`mockups/01`): two inset sections, a header bar each, rows with the
/// 30 pt tile and a title and meta bar, the last section closing with a «Show all» bar.
struct TabListSkeleton: View {
    /// Off for the first 150 ms: the list's background only.
    let shows: Bool
    private let sections = [2, 4]

    var body: some View {
        List {
            if shows {
                ForEach(Array(sections.enumerated()), id: \.offset) { s, count in
                    Section {
                        ForEach(0..<count, id: \.self) { r in row(s * 4 + r) }
                        if s == sections.count - 1 {
                            SkeletonBar(width: 40)
                                .padding(.leading, 42)
                                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                        }
                    } header: {
                        SkeletonBar(width: SkeletonWidths.header(s))
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .scrollDisabled(true)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(L.loading))
        .accessibilityIdentifier("tab.skeleton")
    }

    private func row(_ i: Int) -> some View {
        HStack(spacing: 12) {
            RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Color(.systemFill)).frame(width: 30, height: 30)
            VStack(alignment: .leading, spacing: 10) {
                SkeletonBar(width: SkeletonWidths.title(i))
                if SkeletonWidths.meta(i) > 0 { SkeletonBar(width: SkeletonWidths.meta(i)) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
        }
        .frame(minHeight: SkeletonWidths.meta(i) > 0 ? 62 : 32)
        .padding(.vertical, 4)
    }
}

/// A form's sheet before its fields (`mockups/03`), also across the Face ID that opens saved values: one card per
/// field the form has (a label bar over the field's bar), or three cards before the form is read.
struct FormSkeleton: View {
    let shows: Bool
    /// The form's fields once read; nil before.
    let fields: [FormField]?

    var body: some View {
        List {
            if shows {
                ForEach(Array(cards.enumerated()), id: \.offset) { i, tall in
                    Section {
                        VStack(alignment: .leading, spacing: 10) {
                            SkeletonBar(width: SkeletonWidths.header(i), height: 10)
                            SkeletonBar(width: SkeletonWidths.title(i))
                            if tall { Spacer(minLength: 44) }
                        }
                        .frame(maxWidth: .infinity, minHeight: tall ? 96 : 52, alignment: .topLeading)
                        .padding(.vertical, 6)
                    }
                }
            }
        }
        .listSectionSpacing(20)
        .contentMargins(.top, 8, for: .scrollContent)
        .scrollDisabled(true)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(L.loading))
        .accessibilityIdentifier("form.skeleton")
    }

    /// One card per field (a text area is tall), at most six.
    private var cards: [Bool] {
        guard let fields, !fields.isEmpty else { return [true, false, false] }
        return fields.prefix(6).map { $0.type == .textarea }
    }
}
