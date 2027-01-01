import HubKit
import SwiftUI

/// The attention card (UI0 §1.1, BA1): under the hub's own header «Ждёт вас», one card with the tone's status glyph (23
/// pt in the 30 pt lead column), the module's title at the text column (at most three lines), the subtitle under it
/// (it says whose words the title quotes; it wraps in full, never hyphenated), then a full-width tinted button at the
/// card's insets with the action's icon and label. The title is never drawn as the hub's voice: no hub glyph, no hub
/// sender. At launch, before the fresh document, the card of the snapshot is its place only: still bars where the words
/// will be, and a button that does nothing yet.
struct AttentionCard: View {
    let attention: TabScreen.Attention
    /// Nil for the card's place (`TabBars`).
    var model: ModuleTabModel?
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
    @Environment(AppModel.self) private var app: AppModel?

    private var asks: Bool { model?.confirmingDocument?.id == attention.action.id }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Image(systemName: attention.tone == .danger ? "exclamationmark.circle.fill"
                                                            : "exclamationmark.triangle.fill")
                    .font(.system(size: 23 * scale.tileFactor))
                    .foregroundStyle(attention.tone == .danger ? Color.danger : Color(.systemOrange))
                    .frame(width: 30 * scale.tileFactor)
                    .alignmentGuide(.firstTextBaseline) { [scale] in $0[VerticalAlignment.center] + 6 * scale }
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: attention.title)
                        .font(.body)
                        .skeletonLines(attention.isPlaceholder)
                        .lineLimit(3)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("attention.title")
                    if let subtitle = attention.subtitle {
                        Text(verbatim: subtitle)
                            .font(.subheadline)
                            .skeletonLines(attention.isPlaceholder)
                            .foregroundStyle(Color.label2)
                            .noHyphenation()
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .accessibilityElement(children: .combine)
            Button { model?.chooseAttention() } label: {
                Group {
                    if let symbol = attention.action.symbol {
                        Label { Text(verbatim: attention.action.title) } icon: { Image(systemName: symbol) }
                    } else {
                        Text(verbatim: attention.action.title)
                    }
                }
                .font(.body.weight(.semibold))
                .skeletonLines(attention.isPlaceholder)
                .spins(attention.action.kind?.opens(app?.openingLive) == true
                    || model?.spins(.document(attention.action.id)) == true)
            }
            .buttonStyle(HubTintedButtonStyle(fill: true, height: 50))
            .accessibilityIdentifier("attention.action")
            .question(isPresented: Binding(get: { asks }, set: { if !$0, asks { model?.confirmingDocument = nil } })) {
                Question(message: attention.action.confirm ?? "", action: attention.action.title, destructive: false) {
                    Task { await model?.confirmDocument(attention.action) }
                } cancel: {
                    model?.confirmingDocument = nil
                }
            }
        }
        .padding(.vertical, 8)
        .accessibilityHidden(attention.isPlaceholder)
        // The separator would start at the text column; the card has one row and none.
        .listRowSeparator(.hidden)
    }
}
