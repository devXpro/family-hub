import HubKit
import SwiftUI

// The viewer's address bar (LIVE-SPEC; mock-ups A1): a Safari-like pill in the top line with a lock (https) and the
// page's domain from `meta`, and ↻ beside it. In control and a hand-off a tap turns it into a text field with the full
// address selected and a URL keyboard; the keyboard's Go («Перейти») sends `navigate`, «Отмена», Esc or a tap on the
// picture cancels. In watch the domain shows read-only, with no ↻ and no editing. The module's words (the address) are
// plain text: the host in its ASCII (`xn--`) form, never a link. The domain's end (its registrable part, in the label
// colour) always shows: a long host is cut at its START, so «paypal.com.evil.ru» never reads «paypal.com.ev…».

/// The screen's state as the pill's dot says it on an upright phone (the state pill gives way to the address there).
enum LiveStatusDot: Equatable {
    /// Live: green.
    case live
    /// The assistant asked the person to step in: orange.
    case handoff
    /// Waiting for the module's answer to «Взять управление» or «Готово»: grey.
    case waiting
    /// The line is away and comes back by itself: grey.
    case connecting
}

/// The pill: the lock, the domain and, while the person drives, ↻.
struct LiveAddressPill: View {
    let url: String
    /// Control or a hand-off: ↻ has its place.
    let drives: Bool
    /// A tap edits, and ↻ works (they wait while the line is away).
    let editable: Bool
    /// Landscape: a shorter pill.
    let compact: Bool
    /// Upright: the screen's state as a small dot at the pill's start; nil in landscape (the state pill shows).
    var status: LiveStatusDot?
    let edit: () -> Void
    let reload: () -> Void

    var body: some View {
        HStack(spacing: 6) {
            if let status {
                Circle()
                    .fill(Self.colour(status))
                    .frame(width: 8, height: 8)
                    .accessibilityElement()
                    .accessibilityLabel(Text(Self.label(status)))
                    .accessibilityIdentifier("live.status")
            }
            Button(action: edit) {
                HStack(spacing: 6) {
                    if Self.isSecure(url) {
                        Image(systemName: "lock.fill")
                            .font(.footnote)
                            .foregroundStyle(Color.secondary)
                            .accessibilityHidden(true)
                    }
                    Text(Self.styled(Self.split(Self.domain(url))))
                        .font(.subheadline)
                        .lineLimit(1)
                        // Never the end: the registrable domain is what tells a site from its look-alike.
                        .truncationMode(.head)
                        .environment(\.layoutDirection, .leftToRight)
                        .frame(maxWidth: .infinity, alignment: compact ? .center : .leading)
                }
                .frame(maxHeight: .infinity)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(!editable)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(Text(L.Live.address))
            .accessibilityValue(Text(verbatim: Self.domain(url)))
            .accessibilityAddTraits(editable ? .isButton : .isStaticText)
            .accessibilityRemoveTraits(editable ? [] : .isButton)
            .accessibilityIdentifier("live.address")
            if drives {
                Button(action: reload) {
                    Image(systemName: "arrow.clockwise")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(editable ? Color(.label) : Color(.tertiaryLabel))
                        .frame(width: 36, height: 36)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
                .disabled(!editable)
                .accessibilityLabel(Text(L.Live.reload))
                .accessibilityIdentifier("live.reload")
            }
        }
        .padding(.leading, 14)
        .padding(.trailing, drives ? 4 : 14)
        .frame(height: Self.height(compact))
        .background(Color(.tertiarySystemFill), in: .capsule)
    }

    static func height(_ compact: Bool) -> CGFloat { compact ? 36 : 44 }

    /// The page's domain as the pill shows it: the host in its ASCII form (and a port), no scheme, path or user
    /// info; an address with no host shows as `LiveText.address` writes it.
    static func domain(_ url: String) -> String {
        let parts = LiveText.address(url)
        guard let range = parts.host.range(of: "://") else { return parts.host + parts.rest }
        return String(parts.host[range.upperBound...])
    }

    /// The domain as two runs: the subdomains (secondary) and the registrable end (the label colour): its last two
    /// labels, or three where the last is a country code under a short second level (`bbc.co.uk`, `x.com.pl`), and
    /// the port with it. An IP address or a single label is all end.
    static func split(_ domain: String) -> (head: String, end: String) {
        var host = Substring(domain), port = Substring("")
        if let colon = domain.lastIndex(of: ":"), !domain.contains("/") {
            host = domain[..<colon]
            port = domain[colon...]
        }
        let labels = host.split(separator: ".", omittingEmptySubsequences: false)
        let numeric = host.allSatisfy { $0.isNumber || $0 == "." }
        guard !numeric, labels.count > 2 else { return ("", domain) }
        let short = labels[labels.count - 1].count == 2 && labels[labels.count - 2].count <= 3
        let keep = short ? 3 : 2
        guard labels.count > keep else { return ("", domain) }
        let end = labels.suffix(keep).joined(separator: ".")
        let head = labels.dropLast(keep).joined(separator: ".") + "."
        return (head, end + port)
    }

    private static func styled(_ parts: (head: String, end: String)) -> AttributedString {
        var head = AttributedString(parts.head)
        head.foregroundColor = Color.secondary
        var end = AttributedString(parts.end)
        end.foregroundColor = Color.primary
        return head + end
    }

    static func colour(_ s: LiveStatusDot) -> Color {
        switch s {
        case .live: Color(.systemGreen)
        case .handoff: Color(.systemOrange)
        case .waiting, .connecting: Color(.systemGray)
        }
    }

    static func label(_ s: LiveStatusDot) -> LocalizedStringResource {
        switch s {
        case .live: L.Live.connected
        case .handoff: L.Live.handoff
        case .waiting: L.Live.statusWaiting
        case .connecting: L.Live.connecting
        }
    }

    /// An https page: the pill shows the lock.
    static func isSecure(_ url: String) -> Bool {
        LiveText.address(url).host.hasPrefix("https://")
    }
}

/// The pill's place before the address is known: its shape, the domain as a still bar.
struct LiveAddressBars: View {
    let compact: Bool

    var body: some View {
        SkeletonBar(width: 150)
            .padding(.horizontal, 14)
            .frame(maxWidth: .infinity, alignment: compact ? .center : .leading)
            .frame(height: LiveAddressPill.height(compact))
            .background(Color(.tertiarySystemFill), in: .capsule)
            .accessibilityElement()
            .accessibilityLabel(Text(L.Live.connecting))
    }
}

/// The pill while it edits: the full address selected, a URL keyboard whose Go sends it, and «Отмена».
struct LiveAddressEditor: View {
    let url: String
    let go: (String) -> Void
    let cancel: () -> Void
    @State private var draft = ""
    @State private var selection: TextSelection?
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: 12) {
            TextField(text: $draft, selection: $selection) { Text(L.Live.address) }
                .keyboardType(.URL)
                .textContentType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .focused($focused)
                .onSubmit { go(draft) }
                .onKeyPress(.escape) {
                    cancel()
                    return .handled
                }
                .environment(\.layoutDirection, .leftToRight)
                .accessibilityIdentifier("live.address.field")
                .padding(.horizontal, 14)
                .frame(height: 44)
                .background(Color(.tertiarySystemFill), in: .capsule)
                .overlay { Capsule().strokeBorder(Color.accentColor, lineWidth: 2) }
            Button(action: cancel) { Text(L.cancel).lineLimit(1) }
                .buttonStyle(.borderless)
                .accessibilityIdentifier("live.address.cancel")
        }
        .onAppear {
            draft = url
            focused = true
            // The whole address selected, as Safari does: typing replaces it.
            DispatchQueue.main.async { selection = TextSelection(range: draft.startIndex..<draft.endIndex) }
        }
        .onChange(of: focused) { _, now in
            if !now { cancel() }
        }
    }
}

/// A `notice` as a calm line over the top of the picture, which it does not move; VoiceOver says it when it appears.
struct LiveNoticeView: View {
    let line: LiveNoticeLine

    /// The line's words: «n of m» for a paste, done or partial; none for a `paste_done` without its counts.
    static func text(_ notice: LiveNotice) -> LocalizedStringResource? {
        switch notice {
        case .addressRefused: L.Live.noticeRefused
        case .nothingFocused: L.Live.noticeNothingFocused
        case .navigateFailed: L.Live.noticeNavigateFailed
        case .pastePartial(let n, let m): L.Live.noticePastePartial(n, of: m)
        case .pasteDone(let n, let m): m > 0 ? L.Live.noticePastePartial(n, of: m) : nil
        }
    }

    var body: some View {
        if let text = Self.text(line.notice) {
            row(text)
        }
    }

    private func row(_ text: LocalizedStringResource) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "info.circle")
                .font(.subheadline)
                .foregroundStyle(Color(.systemOrange))
                .accessibilityHidden(true)
            Text(text)
                .font(.subheadline)
                .foregroundStyle(Color.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(.regularMaterial, in: .rect(cornerRadius: 14, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("live.notice")
        .onAppear { announce(text) }
        .onChange(of: line.id) { announce(text) }
    }

    private func announce(_ text: LocalizedStringResource) {
        AccessibilityNotification.Announcement(String(localized: text)).post()
    }
}
