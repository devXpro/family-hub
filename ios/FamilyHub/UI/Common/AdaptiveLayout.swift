import SwiftUI

// Layout parts that keep rows readable at the accessibility sizes of Dynamic Type.

/// A row of a leading picture, texts and a trailing part: side by side up to the large sizes, stacked from the
/// accessibility sizes on, so the texts get the row's whole width instead of a sliver beside the picture.
struct AdaptiveHStack<Content: View>: View {
    var alignment: VerticalAlignment = .center
    var spacing: CGFloat = 12
    @ViewBuilder let content: Content
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if typeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: spacing * 0.6) { content }
        } else {
            HStack(alignment: alignment, spacing: spacing) { content }
        }
    }
}

/// Buttons side by side, or one under another from the accessibility sizes on.
struct AdaptiveButtons<Content: View>: View {
    var spacing: CGFloat = 8
    @ViewBuilder let content: Content
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let layout = typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(spacing: 12)) : AnyLayout(HStackLayout(spacing: spacing))
        layout { content }
    }
}

/// The manual «›» of a tappable row that is not a navigation link; the stacked rows of the accessibility sizes leave it
/// out (the row stays a button for VoiceOver).
struct RowChevron: View {
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if !typeSize.isAccessibilitySize {
            Image(systemName: "chevron.forward")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(.tertiary)
                .accessibilityHidden(true)
        }
    }
}

extension View {
    /// An animation that turns into a short fade with Reduce Motion on.
    func calmAnimation<V: Equatable>(_ animation: Animation = .smooth, value: V) -> some View {
        modifier(CalmAnimation(animation: animation, value: value))
    }

    /// A bar of buttons pinned above the safe area: its words stop growing at the first accessibility size and wrap,
    /// so the content keeps most of the screen.
    func pinnedBottomBar<Bar: View>(@ViewBuilder _ bar: () -> Bar) -> some View {
        safeAreaInset(edge: .bottom) {
            bar().dynamicTypeSize(...DynamicTypeSize.accessibility1)
        }
    }

    /// At most `lines` lines, and as many as it takes from the accessibility sizes on (nothing is cut off there).
    func readableLineLimit(_ lines: Int) -> some View {
        modifier(ReadableLineLimit(lines: lines))
    }
}

private struct CalmAnimation<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(reduceMotion ? .easeOut(duration: 0.15) : animation, value: value)
    }
}

private struct ReadableLineLimit: ViewModifier {
    let lines: Int
    @Environment(\.dynamicTypeSize) private var typeSize

    func body(content: Content) -> some View {
        content.lineLimit(typeSize.isAccessibilitySize ? nil : lines)
    }
}

extension View {
    /// A name that may be one long word (a module, a person): wraps by words, and shrinks a little before a word would
    /// break in the middle at the accessibility sizes.
    func nameText() -> some View {
        lineLimit(3).minimumScaleFactor(0.6)
    }
}

/// How much a tile or badge grows with Dynamic Type: its size times this, at most 1.8 times (the rows stay rows).
/// `@ScaledMetric(relativeTo: .body) private var tileScale = 1` in the view, then `tileScale.tileFactor`.
extension CGFloat {
    var tileFactor: CGFloat { Swift.min(self, 1.8) }
}

// MARK: Words in a status colour

extension Color {
    /// The web's `--success-text`, `--warning-text` and `--danger-text`: the status colours for WORDS, dark enough on the
    /// light background and bright enough on the dark one for WCAG AA. (The plain system colours stay for dots, glyphs
    /// and tiles, as the web's `--success`, `--warning`, `--danger`.)
    static let successText = Color("SuccessText")
    static let warningText = Color("WarningText")
    static let dangerText = Color("DangerText")
}
