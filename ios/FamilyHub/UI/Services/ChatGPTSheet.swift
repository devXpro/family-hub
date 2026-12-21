import SwiftUI
import UIKit

/// What ChatGPT's sheet holds and does: the service's address, Copy (the clipboard and a "Copied" confirmation) and
/// what Share sends. It opens nothing: ChatGPT adds custom connectors only on its website, and a link to chatgpt.com
/// would open the ChatGPT app, which cannot.
@Observable
@MainActor
final class ChatGPTSheetModel: Identifiable {
    /// The service's address, to paste into ChatGPT's "Add custom MCP server".
    let address: String
    /// Grows on each Copy (the haptic's trigger).
    private(set) var copies = 0
    /// The Copy button shows "Copied" until `resetCopied`.
    private(set) var copied = false
    private let write: (String) -> Void

    init(address: String, copy: @escaping (String) -> Void = { UIPasteboard.general.string = $0 }) {
        self.address = address
        self.write = copy
    }

    /// What the Share button sends: the address as plain text, so it pastes as it is (a link would open as a page).
    var shareText: String { address }

    func copyAddress() {
        write(address)
        copies += 1
        copied = true
    }

    func resetCopied() {
        copied = false
    }
}

/// ChatGPT's sheet (C4): the title, one lead sentence, three numbered steps with the service's address in a monospaced,
/// selectable box under step 2 (Copy and Share), and Done. The same words as the web's `connect.chatgpt.sheet.*`.
/// "chatgpt.com" is plain text: the sheet has no links at all.
struct ChatGPTSheet: View {
    let model: ChatGPTSheetModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    Text(L.Services.chatGPTSheetLead)
                        .font(.body)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    VStack(alignment: .leading, spacing: 20) {
                        step(1, L.Services.chatGPTSheetStep1)
                        step(2, L.Services.chatGPTSheetStep2) { AddressBox(model: model) }
                        step(3, L.Services.chatGPTSheetStep3)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 20)
                .padding(.top, 8)
                .padding(.bottom, 16)
            }
            .safeAreaInset(edge: .bottom) {
                PrimaryButton(title: L.Services.chatGPTSheetDone) { dismiss() }
                    .accessibilityIdentifier("chatgpt.sheet.done")
                    .padding(.horizontal, 20)
                    .padding(.vertical, 12)
            }
            .navigationTitle(Text(L.Services.chatGPTSheetTitle))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Image(systemName: "xmark") }
                        .accessibilityLabel(Text(L.close))
                        .accessibilityIdentifier("chatgpt.sheet.close")
                }
            }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
        .accessibilityIdentifier("chatgpt.sheet")
    }

    /// A numbered step: the number's badge (hidden from VoiceOver, the order says it) and the words, then `extra`.
    private func step<Extra: View>(_ number: Int, _ text: LocalizedStringResource,
                                   @ViewBuilder extra: () -> Extra = { EmptyView() }) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(number, format: .number)
                .font(.footnote.weight(.bold).monospacedDigit())
                .onAccent()
                .frame(width: 24, height: 24)
                .background(Color("AccentFill"), in: Circle())
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 12) {
                Text(text)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("chatgpt.step.\(number)")
                extra()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The address under step 2: monospaced and selectable (left to right, whatever the language), with Copy and Share.
private struct AddressBox: View {
    let model: ChatGPTSheetModel

    private var copyButton: some View {
        Button { model.copyAddress() } label: {
            Label { Text(model.copied ? L.copied : L.copy).lineLimit(1) } icon: {
                Image(systemName: model.copied ? "checkmark" : "doc.on.doc")
            }
            .frame(maxWidth: .infinity)
        }
        .buttonStyle(.bordered)
        .accessibilityIdentifier("chatgpt.sheet.copy")
    }

    private var shareButton: some View {
        ShareLink(item: model.shareText) {
            Label { Text(L.Services.chatGPTSheetShare).lineLimit(1) } icon: { Image(systemName: "square.and.arrow.up") }
                .frame(maxWidth: .infinity)
        }
        .buttonStyle(.bordered)
        .accessibilityIdentifier("chatgpt.sheet.share")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(verbatim: model.address.replacingOccurrences(of: "/", with: "/\u{200B}"))
                .font(.callout.monospaced())
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .environment(\.layoutDirection, .leftToRight)
                .accessibilityLabel(Text(L.Services.address))
                .accessibilityValue(Text(verbatim: model.address))
                .accessibilityIdentifier("chatgpt.sheet.address")
            // Side by side when both fit on one line (a long translation of Copy would be cut), else one under the other.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 12) { copyButton; shareButton }
                VStack(spacing: 12) { copyButton; shareButton }
            }
        }
        .padding(14)
        .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .sensoryFeedback(.impact(weight: .light), trigger: model.copies)
        .task(id: model.copies) {
            guard model.copied else { return }
            // The confirmation also reaches VoiceOver, which cannot see the button change.
            AccessibilityNotification.Announcement(String(localized: L.copied)).post()
            try? await Task.sleep(for: .seconds(2))
            model.resetCopied()
        }
    }
}
