import HubKit
import SwiftUI
import UIKit

// The native screen viewer (FORKS Part L, LA1; iD2): a full-screen cover with a top bar (✕, the module's tile, the
// page's title over the state pill, «Готово», the address in mono), the frame in one box in every state, and a bottom
// bar kept right above the keyboard (the session's words from the hub, the hint, the field and «Ввести»). Once over,
// the pill and the controls go but keep their place, drawn as the page; the frame dims uniformly and its card sits on a
// solid surface inside the box. Nothing the hub or the module sends is markup or a link: the words, the page's title
// and its address are plain text. In watch mode (the module's `watching`) the bottom bar is the hub's strip «Ассистент
// работает — вы смотрите» with «Взять управление» in the words card's place; «Готово», the field and taps on the page
// are off.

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
        .onChange(of: model.watching) { _, watching in
            if watching { typing = false }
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
    /// No «Готово»: the screen is over, or view-only.
    private var noDone: Bool { over || model.watching }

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
                Button { model.done() } label: { Text(L.Live.done).font(.headline).lineLimit(1) }
                    .buttonStyle(HubFilledButtonStyle())
                    .disabled(!model.acceptsInput)
                    // Once over or while watching, the control goes but keeps its place.
                    .opacity(noDone ? 0 : 1)
                    .accessibilityHidden(noDone)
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
        let parts = LiveText.address(url)
        Text(Self.styled(parts))
            .font(.footnote.monospaced())
            .lineLimit(1)
            .truncationMode(.middle)
            .environment(\.layoutDirection, .leftToRight)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityLabel(Text(verbatim: parts.host + parts.rest))
    }

    /// The address as two runs of plain text (no Markdown, no link), visible ASCII only (`LiveText.address`: the host
    /// in its `xn--` form, SR3-hub I3): the scheme and host in the label colour, the rest in the secondary one.
    static func styled(_ parts: LiveAddressParts) -> AttributedString {
        var host = AttributedString(parts.host)
        host.foregroundColor = Color.primary
        var rest = AttributedString(parts.rest)
        rest.foregroundColor = Color.secondary
        return host + rest
    }
}

/// The session's words and the hint, then the field and «Ввести».
private struct LiveBottomBar: View {
    @Bindable var model: LiveViewerModel
    var typing: FocusState<Bool>.Binding

    private var over: Bool { model.phase.isOver }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if model.watching {
                LiveWatchStrip(model: model)
            } else {
                LiveWordsView(words: model.words, line: model.controlLine)
                field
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

    private var field: some View {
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
            Button { model.sendText() } label: { Text(L.Live.type).font(.body.weight(.semibold)).lineLimit(1) }
                .buttonStyle(HubTintedButtonStyle())
                .disabled(!model.canSendText)
        }
    }
}

/// The watch strip (W0, the default variant) in the words card's place: the hub's own words «Ассистент работает — вы
/// смотрите» with an eye, and on a phone the primary «Взять управление» on its own line under them. While the request
/// is on its way (or the line reconnects), the button waits.
private struct LiveWatchStrip: View {
    let model: LiveViewerModel

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Image(systemName: "eye.fill")
                    .font(.body)
                    .foregroundStyle(Color.accentTinted)
                    .accessibilityHidden(true)
                Text(L.Live.watching)
                    .font(.subheadline.weight(.semibold))
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button { model.take() } label: {
                HStack(spacing: 8) {
                    if model.taking { ProgressView().tint(.white) }
                    Text(L.Live.take).font(.headline).lineLimit(1)
                }
            }
            .buttonStyle(HubFilledButtonStyle(fill: true))
            .disabled(!model.canTake)
        }
    }
}

/// The words card: the session's title from the hub, as plain text with no prefix of the app's own (the module's words
/// carry their own attribution), or on a screen reached from watch the hub's own line: «Ассистент просит вас
/// вмешаться» after a hand-off (the assistant's speech glyph), «Вы управляете: …» after «Взять управление» (an «i»);
/// then the phone's hint about zoom and «Готово».
private struct LiveWordsView: View {
    let words: String?
    let line: LiveControlLine?

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            if line == .youControl {
                Image(systemName: "info.circle")
                    .font(.body)
                    .foregroundStyle(Color.accentTinted)
                    .accessibilityHidden(true)
            } else if line == .handoff || words != nil {
                Image(systemName: "quote.bubble.fill")
                    .font(.body)
                    .foregroundStyle(Color(.systemOrange))
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                switch line {
                case .handoff:
                    Text(L.Live.handoff)
                        .font(.subheadline.weight(.semibold))
                        .fixedSize(horizontal: false, vertical: true)
                case .youControl:
                    Text(L.Live.youControl)
                        .font(.subheadline)
                        .fixedSize(horizontal: false, vertical: true)
                case nil:
                    EmptyView()
                }
                if let words {
                    Text(verbatim: words)
                        .font(.subheadline)
                        .fixedSize(horizontal: false, vertical: true)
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

/// An end state's card (FORKS Part L; FIXES-built-round1 D-B3, D-B4): a solid surface, a plain glyph, the title, the
/// secondary text, and one action. L04 takes the screen back with the filled «Открыть здесь» (the bar's ✕ closes);
/// idle and unavailable open it again with a tinted button; the others close the viewer with the tinted «Закрыть».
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
            Text(text).font(.subheadline).foregroundStyle(Color.secondary).multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            action.padding(.top, 6)
        }
        // #26: the text column as wide as the frame's box allows, so the titles wrap as the mock-ups' do.
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
        .frame(maxWidth: 352)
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
        case .unavailable:
            // The module does not answer: a warning, orange (D2).
            Image(systemName: "exclamationmark.triangle")
                .font(.system(size: 28))
                .foregroundStyle(Color(.systemOrange))
                .accessibilityHidden(true)
        default:
            Image(systemName: end.symbol)
                .font(.system(size: 28))
                .foregroundStyle(Color.secondary)
                .accessibilityHidden(true)
        }
    }

    private var title: LocalizedStringResource {
        switch end {
        case .replaced: L.Live.replacedTitle
        case .done: L.Live.doneTitle
        case .expired: L.Live.expiredTitle
        case .ended, .endedIdle: L.Live.endedTitle
        case .idle: L.Live.idleTitle
        case .noAccess: L.Live.noAccess
        case .unavailable: L.Live.unavailable(moduleName)
        }
    }

    private var text: LocalizedStringResource {
        switch end {
        case .replaced: L.Live.replacedText
        case .done: L.Live.doneText
        case .expired: L.Live.expiredText
        case .ended: L.Live.endedText
        case .endedIdle: L.Live.endedIdleText
        case .idle: L.Live.idleText
        case .noAccess: L.Live.noAccessText
        case .unavailable: L.Live.unavailableText
        }
    }

    @ViewBuilder private var action: some View {
        switch end {
        case .replaced:
            Button(action: reopen) { Text(L.Live.openHere).font(.headline).lineLimit(1) }
                .buttonStyle(HubFilledButtonStyle())
        case .idle:
            Button(action: reopen) { Text(L.Live.openAgain).font(.headline).lineLimit(1) }
                .buttonStyle(HubTintedButtonStyle())
        case .unavailable:
            Button(action: reopen) { Text(L.Live.retry).font(.headline).lineLimit(1) }
                .buttonStyle(HubTintedButtonStyle())
        case .done, .expired, .ended, .endedIdle, .noAccess:
            Button(action: close) { Text(L.Live.close).font(.headline).lineLimit(1) }
                .buttonStyle(HubTintedButtonStyle())
        }
    }
}

extension LiveEnd {
    /// The card's glyph. The module's `ended` with reason `idle` has the grey pause of the hub's own idle card (R7).
    var symbol: String {
        switch self {
        case .replaced: "laptopcomputer.and.iphone"
        case .expired: "clock"
        case .ended: "stop.circle"
        case .idle, .endedIdle: "pause.circle"
        case .noAccess: "lock"
        case .unavailable: "exclamationmark.triangle"
        case .done: "checkmark"
        }
    }
}
