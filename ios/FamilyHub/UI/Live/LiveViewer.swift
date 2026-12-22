import HubKit
import SwiftUI
import UIKit

// The native screen viewer (FORKS Part L, LA1; iD2): a full-screen cover with a top bar (✕, the module's tile, the
// page's title over the state pill, «Готово», the address in mono), the frame in one box in every state, and a bottom
// bar kept right above the keyboard (the words that asked for the screen, the hint, the field and «Ввести»). Once over,
// the pill and the controls go but keep their place, drawn as the page; the frame dims uniformly and its card sits on a
// solid surface inside the box. Nothing the module sends is markup or a link: the title, the address and the note are
// plain text.

struct LiveViewer: View {
    let hub: ActiveHub
    @State private var model: LiveViewerModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.displayScale) private var displayScale
    @FocusState private var typing: Bool

    init(target: LiveTarget, hub: ActiveHub, model: LiveViewerModel? = nil) {
        self.hub = hub
        _model = State(initialValue: model ?? LiveViewerModel(target: target, opener: ActiveHubLiveOpener(hub: hub)))
    }

    var body: some View {
        GeometryReader { proxy in
            VStack(spacing: 0) {
                LiveTopBar(model: model, moduleName: moduleName) { close() }
                frameArea
                LiveBottomBar(model: model, typing: $typing)
            }
            .background(Color(.systemGroupedBackground))
            .onAppear {
                model.hello = .hello(width: Int(proxy.size.width), height: Int(proxy.size.height),
                                     scale: Double(displayScale))
                model.start()
            }
            #if DEBUG
            // `-fakeLive typing` (L03): text in the field and the keyboard up, once the screen is live.
            .onChange(of: model.phase == .live) { _, live in
                guard live, let text = LiveDebug.typingText, model.text.isEmpty else { return }
                model.text = text
                typing = true
            }
            #endif
        }
        .environment(hub)
        // iD5: no hyphenation anywhere in the viewer (an English typesetting language has no rules for other scripts).
        .typesettingLanguage(Locale.Language(identifier: "en"))
        .onDisappear { model.stop() }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .background: model.enterBackground()
            case .active: model.enterForeground()
            default: break
            }
        }
        .onChange(of: model.phase.isOver) { _, over in
            if over { typing = false }
        }
        .onChange(of: model.closes) { _, closes in
            if closes { dismiss() }
        }
        .sensoryFeedback(.success, trigger: model.phase == .over(.done))
    }

    /// The module's name: the entry's (a push's `module_name`), else the hub's list of modules, else its id.
    private var moduleName: String {
        model.target.moduleName
            ?? hub.moduleScreens?.first { $0.id == model.target.module }?.label
            ?? hub.snapshot?.account?.modules.first { $0.id == model.target.module }?.name
            ?? model.target.module
    }

    private func close() {
        model.stop()
        dismiss()
    }

    // MARK: The frame

    private var frameArea: some View {
        ZStack {
            Color(.systemGroupedBackground)
            LiveFrameBox(model: model, moduleName: moduleName, close: close)
                .padding(.horizontal, 8)
                .padding(.vertical, 8)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
        .onTapGesture { typing = false }
    }
}

// MARK: The bars

/// ✕, the tile, the title over the pill, «Готово»; the address under them.
private struct LiveTopBar: View {
    let model: LiveViewerModel
    let moduleName: String
    let close: () -> Void

    private var over: Bool { model.phase.isOver }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Button(action: close) {
                    Image(systemName: "xmark")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(Color(.label))
                        .frame(width: 44, height: 44)
                }
                .buttonStyle(.plain)
                .glassEffect(.regular.interactive(), in: .circle)
                .accessibilityLabel(Text(L.Live.close))
                ModuleTileView(id: model.target.module, size: .row)
                VStack(alignment: .leading, spacing: 2) {
                    // Before `meta`, the module's name; then the page's title (its tile carries the module's name).
                    Text(verbatim: title)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                    // Once over, the pill goes and the title centres on the tile.
                    if !over { LivePill(connected: model.phase == .live) }
                }
                Spacer(minLength: 8)
                Button { model.done() } label: { Text(L.Live.done).font(.headline) }
                    .buttonStyle(LiveFilledButtonStyle())
                    .disabled(!model.acceptsInput)
                    // Once over, the control goes but keeps its place.
                    .opacity(over ? 0 : 1)
                    .accessibilityHidden(over)
            }
            LiveAddress(url: model.meta?.url ?? "")
                .opacity(model.meta == nil ? 0 : 1)
        }
        .padding(.horizontal, 16)
        .padding(.top, 6)
        .padding(.bottom, 10)
        .background(.bar)
        .overlay(alignment: .bottom) { Divider() }
    }

    private var title: String {
        let page = model.meta?.title ?? ""
        return page.isEmpty ? moduleName : page
    }
}

/// «Подключение…» with a grey dot, or «На связи» with a green one.
private struct LivePill: View {
    let connected: Bool

    var body: some View {
        HStack(spacing: 5) {
            Circle().fill(connected ? Color(.systemGreen) : Color(.systemGray)).frame(width: 7, height: 7)
            Text(connected ? L.Live.connected : L.Live.connecting)
        }
        .font(.caption.weight(.semibold))
        .foregroundStyle(connected ? Color.successText : Color.secondary)
        .accessibilityElement(children: .combine)
    }
}

/// The page's address from `meta`: plain text in mono, left to right, never a link; the scheme and host in the label
/// colour, the rest in the secondary one.
struct LiveAddress: View {
    let url: String

    var body: some View {
        Text(Self.styled(url))
            .font(.footnote.monospaced())
            .lineLimit(1)
            .truncationMode(.middle)
            .environment(\.layoutDirection, .leftToRight)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityLabel(Text(verbatim: url))
    }

    /// The address as two runs of plain text (no Markdown, no link): the host's part in the label colour, the rest in
    /// the secondary one.
    static func styled(_ url: String) -> AttributedString {
        let parts = split(url)
        var host = AttributedString(parts.host)
        host.foregroundColor = Color.primary
        var rest = AttributedString(parts.rest)
        rest.foregroundColor = Color.secondary
        return host + rest
    }

    /// "https://shop.example.net" and "/login?next=/cart"; an address that does not parse is all "rest".
    static func split(_ url: String) -> (host: String, rest: String) {
        guard let c = URLComponents(string: url), c.scheme != nil, let host = c.host, !host.isEmpty,
              let range = url.range(of: host, options: [.caseInsensitive])
        else { return ("", url) }
        var end = range.upperBound
        if let port = c.port {
            let tail = ":\(port)"
            if url[end...].hasPrefix(tail) { end = url.index(end, offsetBy: tail.count) }
        }
        return (String(url[..<end]), String(url[end...]))
    }
}

/// The words that asked for the screen and the hint, then the field and «Ввести».
private struct LiveBottomBar: View {
    @Bindable var model: LiveViewerModel
    var typing: FocusState<Bool>.Binding

    private var over: Bool { model.phase.isOver }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            LiveNoteView(note: model.target.note)
            HStack(spacing: 10) {
                TextField(text: $model.text, prompt: Text(L.Live.field)) { Text(L.Live.field) }
                    .focused(typing)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.send)
                    .onSubmit { model.sendText() }
                    .padding(.horizontal, 16)
                    .frame(minHeight: 44)
                    .background(Color(.tertiarySystemFill), in: Capsule())
                    .disabled(!model.acceptsInput)
                Button { model.sendText() } label: { Text(L.Live.type).font(.body.weight(.semibold)) }
                    .buttonStyle(LiveTintedButtonStyle())
                    .disabled(!model.canSendText)
            }
        }
        .opacity(over ? 0 : 1)
        .accessibilityHidden(over)
        .padding(.horizontal, 16)
        .padding(.top, 12)
        .padding(.bottom, 8)
        // Once over, the space stays but reads as the page: no bar, no hairline.
        .background(over ? AnyShapeStyle(Color(.systemGroupedBackground)) : AnyShapeStyle(.bar))
        .overlay(alignment: .top) { if !over { Divider() } }
    }
}

/// The note (module text, with its own byline when the entry has one) and the phone's hint about zoom and «Готово».
private struct LiveNoteView: View {
    let note: LiveNote?

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            if note != nil {
                Image(systemName: "quote.bubble.fill")
                    .font(.body)
                    .foregroundStyle(Color(.systemOrange))
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                if let note {
                    Text(verbatim: note.text)
                        .font(.subheadline)
                        .fixedSize(horizontal: false, vertical: true)
                    if let byline = note.byline, !byline.isEmpty {
                        Text(verbatim: byline)
                            .font(.footnote)
                            .foregroundStyle(Color.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Text(L.Live.hint)
                    .font(.footnote)
                    .foregroundStyle(Color.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// MARK: The frame's box

/// The box of the frame's aspect, fitted: the picture (or the connecting state), and once over, the dim and the card.
private struct LiveFrameBox: View {
    let model: LiveViewerModel
    let moduleName: String
    let close: () -> Void
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let size = model.size
        ZStack {
            if let frame = model.frame {
                LiveFrameView(image: frame, pageSize: size, interactive: model.acceptsInput,
                              title: model.meta?.title ?? "",
                              onTap: { p in model.tap(x: p.x, y: p.y) },
                              onScroll: { p, v in model.scroll(x: p.x, y: p.y, dx: v.dx, dy: v.dy) })
            } else {
                Rectangle().fill(Color(.secondarySystemGroupedBackground))
                if !model.phase.isOver {
                    VStack(spacing: 12) {
                        ProgressView().controlSize(.large)
                        Text(L.Live.connecting).font(.subheadline).foregroundStyle(Color.secondary)
                    }
                }
            }
            if model.phase.isOver {
                // A uniform dim over the page: 55 % in light, 85 % in dark (no grey slab around the dark card).
                Color.black.opacity(scheme == .dark ? 0.85 : 0.55)
            }
        }
        .aspectRatio(size.aspect, contentMode: .fit)
        .clipShape(.rect(cornerRadius: 8))
        .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(Color(.separator), lineWidth: 0.5) }
        .overlay {
            if let end = model.phase.end {
                LiveEndCard(end: end, moduleName: moduleName, reopen: { model.reopen() }, close: close)
                    .padding(8)
                    .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.2), value: model.phase.isOver)
    }
}

/// An end state's card: a solid surface, a plain glyph, the title, the secondary text, the primary action filled and
/// the close tinted (iD2).
private struct LiveEndCard: View {
    let end: LiveEnd
    let moduleName: String
    let reopen: () -> Void
    let close: () -> Void

    var body: some View {
        VStack(spacing: 6) {
            glyph
            Text(title).font(.headline).multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            if let text {
                Text(text).font(.subheadline).foregroundStyle(Color.secondary).multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            buttons.padding(.top, 6)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 14)
        .frame(maxWidth: 320)
        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 20, style: .continuous))
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var glyph: some View {
        switch end {
        case .done:
            // A plain green circle with a white check.
            Image(systemName: "checkmark")
                .font(.system(size: 17, weight: .bold))
                .foregroundStyle(.white)
                .frame(width: 34, height: 34)
                .background(Color(.systemGreen), in: .circle)
                .accessibilityHidden(true)
        default:
            Image(systemName: symbol)
                .font(.system(size: 28))
                .foregroundStyle(Color.secondary)
                .accessibilityHidden(true)
        }
    }

    private var symbol: String {
        switch end {
        case .replaced: "laptopcomputer.and.iphone"
        case .expired: "clock"
        case .ended: "stop.circle"
        case .idle: "pause.circle"
        case .noAccess: "lock"
        case .unavailable: "exclamationmark.circle"
        case .done: "checkmark"
        }
    }

    private var title: LocalizedStringResource {
        switch end {
        case .replaced: L.Live.replacedTitle
        case .done: L.Live.doneTitle
        case .expired: L.Live.expiredTitle
        case .ended: L.Live.endedTitle
        case .idle: L.Live.idleTitle
        case .noAccess: L.Live.noAccess
        case .unavailable: L.Live.unavailable(moduleName)
        }
    }

    private var text: LocalizedStringResource? {
        switch end {
        case .replaced: L.Live.replacedText
        case .done: L.Live.doneText
        case .expired: L.Live.expiredText
        case .ended: L.Live.endedText
        case .idle, .noAccess, .unavailable: nil
        }
    }

    @ViewBuilder private var buttons: some View {
        let closeButton = Button(action: close) { Text(L.Live.close).font(.headline) }
            .buttonStyle(LiveTintedButtonStyle())
        if let again = reopenWords {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    closeButton
                    Button(action: reopen) { Text(again).font(.headline) }.buttonStyle(LiveFilledButtonStyle())
                }
                VStack(spacing: 8) {
                    Button(action: reopen) { Text(again).font(.headline) }
                        .buttonStyle(LiveFilledButtonStyle(fill: true))
                    Button(action: close) { Text(L.Live.close).font(.headline) }
                        .buttonStyle(LiveTintedButtonStyle(fill: true))
                }
            }
        } else {
            closeButton
        }
    }

    private var reopenWords: LocalizedStringResource? {
        switch end {
        case .replaced: L.Live.openHere
        case .idle: L.Live.openAgain
        case .unavailable: L.Live.retry
        default: nil
        }
    }
}

// MARK: The buttons (iD3, iD4)

/// A colour by its light and dark hex: the hub's tokens, never the system's palette (iD3).
private func liveColor(_ light: UInt32, _ lightAlpha: CGFloat = 1, _ dark: UInt32, _ darkAlpha: CGFloat = 1) -> Color {
    Color(UIColor { traits in
        let isDark = traits.userInterfaceStyle == .dark
        let hex = isDark ? dark : light
        return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                       blue: CGFloat(hex & 0xFF) / 255, alpha: isDark ? darkAlpha : lightAlpha)
    })
}

/// The filled button: the exact `--accent-fill` (`AccentFill`), white words; disabled, the shared grey look.
struct LiveFilledButtonStyle: ButtonStyle {
    var fill = false

    func makeBody(configuration: Configuration) -> some View {
        StyledBody(configuration: configuration, fill: fill)
    }

    private struct StyledBody: View {
        let configuration: ButtonStyleConfiguration
        let fill: Bool
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            configuration.label
                .lineLimit(1)
                .foregroundStyle(enabled ? Color.white : Color(.tertiaryLabel))
                .padding(.horizontal, 18)
                .frame(maxWidth: fill ? .infinity : nil, minHeight: 44)
                .background(enabled ? Color("AccentFill") : Color(.tertiarySystemFill), in: Capsule())
                .contentShape(Capsule())
                .opacity(configuration.isPressed ? 0.75 : 1)
        }
    }
}

/// The one tinted button (iD4): `--accent-tint` (12 % light, 18 % dark) under `--accent-tinted` words; disabled, the
/// shared grey look.
struct LiveTintedButtonStyle: ButtonStyle {
    var fill = false

    func makeBody(configuration: Configuration) -> some View {
        StyledBody(configuration: configuration, fill: fill)
    }

    private struct StyledBody: View {
        let configuration: ButtonStyleConfiguration
        let fill: Bool
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            configuration.label
                .lineLimit(1)
                .foregroundStyle(enabled ? liveColor(0x005BB5, 1, 0x64B0FF, 1) : Color(.tertiaryLabel))
                .padding(.horizontal, 16)
                .frame(maxWidth: fill ? .infinity : nil, minHeight: 44)
                .background(enabled ? liveColor(0x0066CC, 0.12, 0x0A84FF, 0.18) : Color(.tertiarySystemFill),
                            in: Capsule())
                .contentShape(Capsule())
                .opacity(configuration.isPressed ? 0.6 : 1)
        }
    }
}
