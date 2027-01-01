import SwiftUI
import UIKit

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

    /// `pinnedBottomBar` for a sheet with text fields: the bar sits under the content instead of floating over it. With
    /// the keyboard up a bottom inset leaves a short list (one that fits above the keyboard but not above the keyboard
    /// and the bar) running under the bar, with nothing to scroll, and a long one does not scroll its focused field
    /// clear of the bar. Here the keyboard shrinks the content's own frame, so the list scrolls its focused field into
    /// the space that is really left, above the bar and the keyboard.
    func keyboardSafeBottomBar<Bar: View>(@ViewBuilder _ bar: () -> Bar) -> some View {
        VStack(spacing: 0) {
            self
            bar()
                .dynamicTypeSize(...DynamicTypeSize.accessibility1)
                .padding(.top, 8)
        }
        .background(Color(.systemGroupedBackground).ignoresSafeArea())
    }

    /// Keeps the focused field of a list in view: once the list has its room above the keyboard, it scrolls the least it
    /// takes to bring that field's row on screen, in one move. The
    /// fields are the list's `ForEach` rows, identified by the same keys `focus` holds.
    func scrollsFocusIntoView(_ focus: FocusState<String?>.Binding) -> some View {
        modifier(ScrollsFocusIntoView(focus: Binding(get: { focus.wrappedValue }, set: { focus.wrappedValue = $0 })))
    }

    /// `scrollsFocusIntoView` for a form that keeps the focused field's key itself (fields backed by UIKit).
    func scrollsFocusIntoView(_ focus: Binding<String?>) -> some View {
        modifier(ScrollsFocusIntoView(focus: focus))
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

private struct ScrollsFocusIntoView: ViewModifier {
    var focus: Binding<String?>
    /// The keyboard's frame on the screen; nil while it is away.
    @State private var keyboard: CGRect?
    /// The one scroll still to come.
    @State private var scroll: Task<Void, Never>?

    func body(content: Content) -> some View {
        ScrollViewReader { proxy in
            content
                .contentMargins(.bottom, 16, for: .scrollContent)
                .onChange(of: focus.wrappedValue) {
                    // With the keyboard up the list has its height already. Else the keyboard is on its way and says when
                    // (below), or there is none (a hardware keyboard).
                    reveal(proxy, after: keyboard == nil ? .milliseconds(600) : .zero)
                }
                .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidChangeFrameNotification)) { note in
                    let end = note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect ?? .zero
                    let bottom = (note.object as? UIScreen)?.bounds.maxY ?? .infinity
                    let frame = end.height > 0 && end.minY < bottom ? end : nil
                    guard frame != keyboard else { return }
                    keyboard = frame
                    // The list takes its new height a moment after the keyboard has finished.
                    if frame != nil { reveal(proxy, after: .milliseconds(150)) }
                }
        }
    }

    private func reveal(_ proxy: ScrollViewProxy, after delay: Duration) {
        scroll?.cancel()
        guard focus.wrappedValue != nil else { return }
        scroll = Task {
            if delay > .zero { try? await Task.sleep(for: delay) }
            guard !Task.isCancelled, let key = focus.wrappedValue else { return }
            withAnimation(.easeOut(duration: 0.2)) { proxy.scrollTo(key) }
        }
    }
}
