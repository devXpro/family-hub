import SwiftUI
import UIKit

// A question before an action (iD5, R5, FIXES-ios-round2): a popover at least 300 pt wide at the row or button it is
// about, so it stays in sight, with no hyphenation. The system's confirmation dialog is a popover of about 240 pt on
// iOS 26, where Russian questions hyphenate, so the app draws the question: what happens (the module's or the hub's
// words), the action (tinted red when destructive) and «Отмена» (tinted). It opens under its anchor when there is
// room and over it when there is not: it never leaves the screen and never covers the tab bar.

/// What a question says and does.
struct Question {
    /// A short bold title; nil: the message is the question.
    var title: String?
    let message: String
    let action: String
    var destructive = true
    let confirm: () -> Void
    let cancel: () -> Void
}

struct QuestionView: View {
    let question: Question

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let title = question.title {
                Text(verbatim: title)
                    .font(.headline)
                    .noHyphenation()
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(verbatim: question.message)
                .font(question.title == nil ? .body : .subheadline)
                .foregroundStyle(question.title == nil ? Color.primary : Color.secondary)
                .noHyphenation()
                .fixedSize(horizontal: false, vertical: true)
            VStack(spacing: 8) {
                Button(role: question.destructive ? .destructive : nil, action: question.confirm) {
                    Text(verbatim: question.action).font(.body.weight(.semibold)).noHyphenation()
                }
                .buttonStyle(HubTintedButtonStyle(danger: question.destructive, fill: true))
                .accessibilityIdentifier("question.confirm")
                Button(action: question.cancel) {
                    Text(L.cancel).font(.body.weight(.semibold))
                }
                .buttonStyle(HubTintedButtonStyle(fill: true))
                .accessibilityIdentifier("question.cancel")
            }
            .padding(.top, 10)
        }
        .padding(18)
        .frame(width: 300)
        .presentationCompactAdaptation(.popover)
    }
}

extension View {
    /// Asks `question` in a popover at this view while `isPresented`.
    func question(isPresented: Binding<Bool>, _ question: @escaping () -> Question) -> some View {
        modifier(QuestionPlacement(isPresented: isPresented, question: question))
    }
}

/// Where the question opens: under its anchor, or over it when the popover (about 260 pt) would reach the tab bar's
/// band at the screen's bottom (about 110 pt with the home indicator).
private struct QuestionPlacement: ViewModifier {
    @Binding var isPresented: Bool
    let question: () -> Question
    @State private var anchor = Anchor()

    /// Where the anchor's bottom is: read when the question opens. Not a state of the view: it changes on every step of a
    /// scroll, and nothing is drawn from it.
    private final class Anchor { var maxY: CGFloat = 0 }

    /// The popover's height, and the floating tab bar's band with the home indicator.
    static let popoverHeight: CGFloat = 260
    static let tabBarBand: CGFloat = 110

    func body(content: Content) -> some View {
        content
            .onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).maxY } action: { [anchor] in anchor.maxY = $0 }
            .popover(isPresented: $isPresented, attachmentAnchor: .rect(.bounds), arrowEdge: opensAbove ? .bottom : .top) {
                QuestionView(question: question())
            }
    }

    private var opensAbove: Bool {
        Self.opensAbove(anchorMaxY: anchor.maxY, screenHeight: Self.screenHeight)
    }

    /// The popover would reach the tab bar's band: it opens over its anchor.
    static func opensAbove(anchorMaxY: CGFloat, screenHeight: CGFloat) -> Bool {
        anchorMaxY + popoverHeight > screenHeight - tabBarBand
    }

    @MainActor static var screenHeight: CGFloat {
        (UIApplication.shared.connectedScenes.first as? UIWindowScene)?.screen.bounds.height ?? 874
    }
}
