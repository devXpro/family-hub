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
    /// The connector's name, for a sheet that asks to enter one (the bundle's «Family Hub»); nil for a service, which
    /// ChatGPT names by itself.
    let name: String?
    /// Grows on each Copy (the haptic's trigger).
    private(set) var copies = 0
    /// The Copy button shows "Copied" until `resetCopied`.
    private(set) var copied = false
    private let write: (String) -> Void

    init(address: String, name: String? = nil, copy: @escaping (String) -> Void = { UIPasteboard.general.string = $0 }) {
        self.address = address
        self.name = name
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
                        if let name = model.name {
                            step(2, L.Services.bundleChatGPTStep2(ServicesFormat.quote(name))) { AddressBox(model: model) }
                        } else {
                            step(2, L.Services.chatGPTSheetStep2) { AddressBox(model: model) }
                        }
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
            if let name = model.name {
                Text(L.Services.bundleChatGPTName)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                NameCopyRow(name: name)
                Divider()
                Text(L.Services.address)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            Text(verbatim: breakableAddress(model.address))
                .font(.footnote.monospaced())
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

/// The connector's name with its own copy button: the person types or pastes it into ChatGPT's «Name» field.
private struct NameCopyRow: View {
    let name: String
    @State private var copies = 0
    @State private var copied = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(verbatim: name)
                .font(.footnote.monospaced())
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .environment(\.layoutDirection, .leftToRight)
                .accessibilityIdentifier("chatgpt.sheet.name")
            Button {
                UIPasteboard.general.string = name
                copies += 1
                copied = true
            } label: {
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(Text(copied ? L.copied : L.copy))
            .accessibilityIdentifier("chatgpt.sheet.name.copy")
        }
        .sensoryFeedback(.impact(weight: .light), trigger: copies)
        .task(id: copies) {
            guard copied else { return }
            try? await Task.sleep(for: .seconds(2))
            copied = false
        }
    }
}

/// One break rule for an address: it may wrap after any `/` but the last, so the last segment never hangs alone
/// («…/mcp/» and «all»). In the footnote's monospaced size the bundle's address is one line on a phone; a longer one
/// wraps before `mcp/<id>`.
func breakableAddress(_ url: String) -> String {
    guard let last = url.lastIndex(of: "/") else { return url }
    let head = url[..<last].replacingOccurrences(of: "/", with: "/\u{200B}")
    // A word joiner after the last "/" keeps «mcp/<id>» together: the line breaker would otherwise break there.
    return head + "/\u{2060}" + url[url.index(after: last)...]
}

/// A text that wraps at word boundaries only. SwiftUI's `Text` and `UILabel` hyphenate long words on their own and
/// have no switch for it, which splits a service's name across two lines; a TextKit 1 layout manager with
/// `hyphenationFactor` 0 does not.
struct UnhyphenatedText: UIViewRepresentable {
    let text: String
    var style: UIFont.TextStyle = .subheadline
    var color: UIColor = .label

    func makeUIView(context: Context) -> UITextView {
        let view = UITextView(usingTextLayoutManager: false)
        view.isEditable = false
        view.isSelectable = false
        view.isScrollEnabled = false
        view.backgroundColor = .clear
        view.textContainerInset = .zero
        view.textContainer.lineFragmentPadding = 0
        view.adjustsFontForContentSizeCategory = true
        view.layoutManager.hyphenationFactor = 0
        view.isAccessibilityElement = true
        view.setContentHuggingPriority(.defaultLow, for: .horizontal)
        view.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        return view
    }

    func updateUIView(_ view: UITextView, context: Context) {
        let paragraph = NSMutableParagraphStyle()
        paragraph.hyphenationFactor = 0
        paragraph.usesDefaultHyphenation = false
        view.attributedText = NSAttributedString(string: text, attributes: [
            .font: UIFont.preferredFont(forTextStyle: style), .foregroundColor: color, .paragraphStyle: paragraph])
        view.accessibilityLabel = text
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: UITextView, context: Context) -> CGSize? {
        let width = proposal.width ?? 10_000
        return uiView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
    }
}
