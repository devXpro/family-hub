import HubKit
import SwiftUI

// The skeletons of «Screen = one frame» (the owner's pick 31.12: variant A, still bars, `mockups/01`–`03`): the screen's
// own containers and sizes, with each text a still rounded bar in the system fill, no shimmer. When they show and how long
// they stay is the `Gate`'s.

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
            // A meta line's «·» is no word.
            guard bounds.width > 6 else { continue }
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
    static func header(_ i: Int) -> CGFloat { [86, 58, 102][i % 3] }
}

extension EnvironmentValues {
    /// The view draws the place of something not known yet (`asBars`): its tiles, circles and buttons are still shapes.
    @Entry var drawsBars = false
}

extension View {
    /// Draws a view filled with stand-ins (`TabDocument.shape`, `TabPage.shape`) as still bars: the same view with the
    /// same sizes, so what replaces it moves nothing. Nothing in it can be tapped or is read out.
    @ViewBuilder func asBars(_ on: Bool = true) -> some View {
        if on {
            textRenderer(SkeletonLines())
                .environment(\.drawsBars, true)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
        } else {
            self
        }
    }
}

/// A module tab's rows before its document, inside the tab's own list: the tab's last shape, drawn by the views that draw
/// its rows.
struct TabBars: View {
    /// `TabDocument.shape`.
    var shape: TabDocument = .anyShape

    var body: some View {
        let screen = TabScreen(shape, label: "")
        if let attention = screen.attention {
            Section {
                AttentionCard(attention: attention).asBars()
            } header: {
                Text(L.Tabs.attentionHeader).asBars()
            }
        }
        if screen.isEmpty {
            // The empty state's picture and two lines.
            Section {
                VStack(spacing: 14) {
                    RoundedRectangle(cornerRadius: 12, style: .continuous).fill(Color(.systemFill)).frame(width: 48, height: 48)
                    SkeletonBar(width: 150, height: 16)
                    SkeletonBar(width: 220)
                }
                .frame(maxWidth: .infinity)
                .padding(.top, screen.attention == nil ? 72 : 24)
                .listRowBackground(Color.clear)
                .accessibilityHidden(true)
            }
        }
        ForEach(screen.sections) { section in
            let column = LeadColumn(section)
            Section {
                ForEach(section.shownRows) { row in TabRowBars(row: row, column: column).asBars() }
                if section.foldsRows { ShowAllRow(section: section, column: column).asBars() }
            } header: {
                SectionHeader(section: section).asBars()
            } footer: {
                if let footer = section.footer { Text(verbatim: footer).noHyphenation().asBars() }
            }
        }
    }
}
