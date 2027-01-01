import HubKit
import SwiftUI
import UIKit

// The native screen viewer (FORKS Part L, LA1; iD2): a full-screen cover with a top bar (✕, the module's tile and the
// page's title over the state pill, or once live the address pill with ↻ (LIVE-SPEC), «Готово»), the frame in one box in every state, and a bottom
// bar with the session's words from the hub (JOY T1: no text field; a tap into the page's own field raises the phone's
// keyboard, and the scroll stick with ⌨ above it floats in a corner in control). Once over, the pill and the controls
// go but keep their place, drawn as the page; the frame dims uniformly and its card sits on a solid surface inside the
// box. Nothing the hub or the module sends is markup or a link: the words, the page's title and its address are plain
// text. In watch mode (the module's `watching`) the bottom bar is the hub's strip «Ассистент работает — вы смотрите»
// with «Взять управление» in the words card's place; «Готово», the stick, the keyboard and taps on the page are off.
//
// «Screen = one frame»: `openLive` starts the model at the tap and presents this cover when the first picture is there,
// or after a moment with still bars in the shape the module's screen had last time. Everything then comes in one turn. A
// later change of the bars is one move, and a reconnect or the end moves nothing.

struct LiveViewer: View {
    let model: LiveViewerModel
    let hub: ActiveHub
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.displayScale) private var displayScale
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    @Environment(\.colorScheme) private var colorScheme
    /// The frame's scroll view, for the stick's wheel place.
    @State private var frameHandle = LiveFrameHandle()
    /// «Тёмный экран»: the person's tap, kept on this iPhone ("" until they tap: the colour scheme decides).
    @AppStorage(LiveDarkScreen.key) private var darkStored = ""

    var body: some View {
        GeometryReader { proxy in
            // The cover was waited for already: its bars come with it.
            Gate(isWhole: model.phase != .connecting, waitingSince: .now - ScreenTiming.threshold) { phase in
                let still = phase != .whole
                VStack(spacing: 0) {
                    LiveTopBar(model: model, moduleName: moduleName, still: still, compact: compact,
                               dark: darkScreen) { close() }
                    frameArea(still: still)
                    // T1: no text bar; what is left (the words, the hub's lines, the watch strip) goes while typing.
                    if still {
                        LiveBottomBars(bar: model.last?.bar ?? .none, compact: compact)
                    } else if LiveBottomBar.shows(model) {
                        LiveBottomBar(model: model)
                    }
                }
            }
            .id(model.openings)
            .background(Color(.systemGroupedBackground))
            .onAppear {
                // For the lines after the first one, which was opened at the tap.
                model.hello = .hello(width: Int(proxy.size.width), height: Int(proxy.size.height),
                                     scale: Double(displayScale))
            }
            #if DEBUG
            // `-fakeLive typing` (L03): the keyboard up by hand, once the screen is live.
            .onChange(of: model.phase == .live) { _, live in
                if live, LiveDebug.typing { model.showKeyboard() }
            }
            #endif
        }
        .environment(hub)
        // iD5: no hyphenation anywhere in the viewer (an English typesetting language has no rules for other scripts).
        .typesettingLanguage(Locale.Language(identifier: "en"))
        // The viewer alone may turn to landscape; the app is portrait again once it closes.
        .onAppear { OrientationLock.allowLandscape(true) }
        .onDisappear {
            model.stop()
            OrientationLock.allowLandscape(false)
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .background: model.enterBackground()
            case .active: model.enterForeground()
            default: break
            }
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
            ?? hub.data[.account]?.modules.first { $0.id == model.target.module }?.name
            ?? model.target.module
    }

    /// «Тёмный экран» on or off: the stored tap, else the colour scheme; a tap stores its choice.
    private var darkScreen: Binding<Bool> {
        Binding(get: { LiveDarkScreen.isOn(stored: darkStored, scheme: colorScheme) },
                set: { darkStored = LiveDarkScreen.stored($0) })
    }

    /// Landscape on a phone: the chrome compacts, so the frame gets the height.
    private var compact: Bool { verticalSizeClass == .compact }

    private func close() {
        model.stop()
        dismiss()
    }

    // MARK: The frame

    /// The whole free area between the bars (or the keyboard): the zoomable picture over all of it, and at zoom 1 the
    /// box of its aspect (the connecting state, and once over the dim and the card) at the same place; in control the
    /// scroll stick and ⌨ float in a corner, and the hidden field holds the keyboard for the page. The scroll view is
    /// there from the start, under the still box, so that the first picture is only a picture more.
    private func frameArea(still: Bool) -> some View {
        ZStack {
            Color(.systemGroupedBackground)
            LiveFrameView(image: still ? nil : model.frame, pageSize: model.size, zoomable: !still && model.zoomable,
                          sendsInput: model.acceptsInput, darkScreen: darkScreen.wrappedValue,
                          fitMargin: LiveFrameBox.margin,
                          title: model.meta?.title ?? "",
                          field: model.keyboard ? model.focus?.rect : nil,
                          fieldCount: model.focusCount,
                          handle: frameHandle,
                          agentTap: model.agentTap,
                          onTap: { p in model.tap(x: p.x, y: p.y) },
                          onScroll: { p, v in model.scroll(x: p.x, y: p.y, dx: v.dx, dy: v.dy) },
                          onMiss: {
                              model.hideKeyboard()
                              model.editAddress(false)
                          })
            LiveFrameBox(model: model, still: still, moduleName: moduleName, close: close)
                .padding(LiveFrameBox.margin)
        }
        // A tap beside the picture lowers the keyboard (the picture's `onMiss`); a tap on it is the page's, and the
        // model decides (no tap gesture here that could race the page's tap).
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .overlay(alignment: .topLeading) {
            LiveKeyField(active: !still && model.keyboard, focus: model.focus,
                         onText: { model.type($0) }, onKey: { model.press($0) }, onPaste: { model.paste($0) },
                         onHide: { model.hideKeyboard() })
                .frame(width: 1, height: 1)
        }
        .overlay {
            // Comes with the first picture at once; it fades only when it steps aside and back.
            if !still { stick }
        }
        .overlay(alignment: .top) { notice }
    }

    private var stick: some View {
        ZStack {
            if model.showsStick {
                GeometryReader { g in
                    LiveScrollStick(area: g.size, anchor: { frameHandle.centre },
                                    scroll: { p, v in model.scroll(x: p.x, y: p.y, dx: v.dx, dy: v.dy) },
                                    showKeyboard: { model.showKeyboard() },
                                    paste: { model.paste($0) })
                }
                .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.2), value: model.showsStick)
    }

    /// The module's answer to a paste or an address, over the picture for a moment.
    private var notice: some View {
        ZStack {
            if let line = model.notice {
                LiveNoticeView(line: line)
                    .padding(LiveFrameBox.margin + 8)
                    .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.2), value: model.notice)
        .allowsHitTesting(false)
    }
}

// MARK: The bars

/// ✕, the tile and the title over the state pill (before the screen is live and once over) or the address pill,
/// «Готово», the «Тёмный экран» moon.
private struct LiveTopBar: View {
    let model: LiveViewerModel
    let moduleName: String
    /// Nothing of the screen is known yet: still bars in the last one's shape.
    let still: Bool
    /// Landscape: one row, the address pill after the title.
    let compact: Bool
    /// «Тёмный экран».
    @Binding var dark: Bool
    let close: () -> Void

    private var over: Bool { model.phase.isOver }

    /// The address pill shows in the title's place: the module said its address, and the screen is not over.
    private var showsPill: Bool { still || (model.meta != nil && !over) }

    var body: some View {
        Group {
            if model.editingAddress {
                LiveAddressEditor(url: model.meta?.url ?? "", go: { model.navigate($0) },
                                  cancel: { model.editAddress(false) })
            } else {
                row
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, compact ? 2 : 6)
        .padding(.bottom, compact ? 4 : 10)
        .background(.bar)
        .overlay(alignment: .bottom) { Divider() }
    }

    /// ✕, the pill (upright: in the tile's and the title's place; on its side after them), «Готово», the moon.
    private var row: some View {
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
            if showsPill && !compact {
                pill
            } else {
                ModuleTileView(id: model.target.module, size: .row)
                VStack(alignment: .leading, spacing: 2) {
                    // The page's title (the tile carries the module's name); without one, the module's name.
                    Text(verbatim: title)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                        .skeletonLines(still)
                    // Once over, the pill goes and the title centres on the tile.
                    if !over { LivePill(connected: model.phase == .live).opacity(still ? 0 : 1) }
                }
                Spacer(minLength: 8)
                if showsPill { pill.frame(maxWidth: 280) }
            }
            Button { model.done() } label: {
                Text(L.Live.done).font(.headline).lineLimit(1).opacity(still ? 0 : 1)
            }
            .buttonStyle(HubFilledButtonStyle())
            .disabled(still || !model.acceptsInput)
            // Once over or while watching, the control goes but keeps its place.
            .opacity(showsDone ? 1 : 0)
            .accessibilityHidden(still || !showsDone)
            // «Тёмный экран», last as on the web (a hidden «Готово» leaves no hole after it): a toggle, so
            // VoiceOver reads its state. Off, a grey circle with an outlined moon; on, a tinted one, the moon filled.
            Toggle(isOn: $dark) {
                Image(systemName: dark ? "moon.fill" : "moon")
                    .font(.body.weight(.semibold))
                    .foregroundStyle(dark ? Color.accentTinted : Color(.label))
                    .frame(width: 44, height: 44)
                    .background(dark ? Color.accentTint : Color(.tertiarySystemFill), in: .circle)
                    .contentShape(.circle)
            }
            .toggleStyle(.button)
            .buttonStyle(.plain)
            .accessibilityLabel(Text(L.Live.darkScreen))
            .accessibilityIdentifier("live.darkScreen")
        }
    }

    /// «Готово» has its place: the person drives, or (still bars) did the last time.
    private var showsDone: Bool { still ? model.last?.bar != .watching : model.drives }

    @ViewBuilder private var pill: some View {
        if still {
            LiveAddressBars(compact: compact)
        } else {
            LiveAddressPill(url: model.meta?.url ?? "", drives: model.drives, editable: model.addressEditable,
                            compact: compact, status: compact ? nil : model.statusDot,
                            edit: { model.editAddress(true) }, reload: { model.reload() })
        }
    }

    private var title: String {
        let page = still ? "" : model.meta?.title ?? ""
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

/// What is left of the bottom bar after T1 (JOY: the text bar went; the page's own fields raise the keyboard): the
/// session's words or the hub's control line, and while watching only the watch strip in their place (FB, option B:
/// each mode uses all its space; the picture re-fits once when the bar changes). In landscape each is one row. Once the
/// screen is over the bar keeps what it said, drawn empty: the end moves nothing.
struct LiveBottomBar: View {
    let model: LiveViewerModel
    @Environment(\.verticalSizeClass) private var verticalSizeClass

    private var over: Bool { model.phase.isOver }
    private var compact: Bool { verticalSizeClass == .compact }

    /// The bar shows when it has something to say, and never while the keyboard is up (the picture gets the height).
    static func shows(_ model: LiveViewerModel) -> Bool {
        guard !model.keyboard else { return false }
        return model.restart != nil || kind(model) != .none
    }

    static func kind(_ model: LiveViewerModel) -> LiveShape.Bar {
        if model.mode == .watching { return .watching }
        return model.words != nil || model.controlLine != nil ? .words : .none
    }

    var body: some View {
        VStack(alignment: .leading, spacing: compact ? 6 : 12) {
            // The program behind the screen restarted: the hub's line above the words card or the watch strip.
            if let restart = model.restart {
                LiveRestartLine(reason: restart, compact: compact)
            }
            switch Self.kind(model) {
            case .watching: LiveWatchStrip(model: model, compact: compact)
            case .words: LiveWordsView(words: model.words, line: model.controlLine, compact: compact)
            case .none: EmptyView()
            }
        }
        .opacity(over ? 0 : 1)
        .accessibilityHidden(over)
        // Once over, the space stays but reads as the page: no bar, no hairline.
        .modifier(LiveBarChrome(compact: compact, isEmpty: over))
    }
}

/// The bottom bar's surface.
private struct LiveBarChrome: ViewModifier {
    let compact: Bool
    var isEmpty = false

    func body(content: Content) -> some View {
        content
            .padding(.horizontal, 16)
            .padding(.top, compact ? 6 : 12)
            .padding(.bottom, compact ? 4 : 8)
            .background(isEmpty ? AnyShapeStyle(Color(.systemGroupedBackground)) : AnyShapeStyle(.bar))
            .overlay(alignment: .top) { if !isEmpty { Divider() } }
    }
}

/// The bottom bar before the screen is known: what it had the last time, as still bars of the same height.
struct LiveBottomBars: View {
    let bar: LiveShape.Bar
    let compact: Bool

    var body: some View {
        switch bar {
        case .none: EmptyView()
        case .words:
            line(.top, symbol: "quote.bubble.fill") {
                Text(verbatim: compact ? " " : "\n").font(.subheadline).hidden().overlay(alignment: .leading) { bars }
            }
                .modifier(LiveBarChrome(compact: compact))
                .accessibilityHidden(true)
        case .watching:
            let layout = compact ? AnyLayout(HStackLayout(spacing: 12)) : AnyLayout(VStackLayout(spacing: 12))
            layout {
                line(.firstTextBaseline, symbol: "eye.fill") {
                    Text(L.Live.watching).font(.subheadline.weight(.semibold)).wraps(compact).skeletonLines(true)
                }
                Button {} label: { Text(L.Live.take).font(.headline).lineLimit(1).opacity(0) }
                    .buttonStyle(HubFilledButtonStyle(fill: !compact))
                    .disabled(true)
            }
            .modifier(LiveBarChrome(compact: compact))
            .accessibilityHidden(true)
        }
    }

    /// The bar's own row with its symbol as a still dot: as tall as the real one.
    private func line(_ alignment: VerticalAlignment, symbol: String, @ViewBuilder _ words: () -> some View)
        -> some View {
        HStack(alignment: alignment, spacing: 10) {
            Image(systemName: symbol).font(.body).opacity(0).overlay { Circle().fill(Color(.systemFill)) }
            words()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var bars: some View {
        VStack(alignment: .leading, spacing: 8) {
            SkeletonBar(width: 236)
            if !compact { SkeletonBar(width: 152) }
        }
    }
}

/// The watch strip (W0, the default variant) in the words card's place: the hub's own words «Ассистент работает — вы
/// смотрите» with an eye, and on a phone the primary «Взять управление» on its own line under them. While the request
/// is on its way (or the line reconnects), the button waits.
private struct LiveWatchStrip: View {
    let model: LiveViewerModel
    /// Landscape: the button at the strip's trailing end.
    let compact: Bool

    var body: some View {
        if compact {
            HStack(spacing: 12) {
                words
                take
            }
        } else {
            VStack(alignment: .leading, spacing: 12) {
                words
                take.buttonStyle(HubFilledButtonStyle(fill: true))
            }
        }
    }

    private var words: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "eye.fill")
                .font(.body)
                .foregroundStyle(Color.accentTinted)
                .accessibilityHidden(true)
            Text(L.Live.watching)
                .font(.subheadline.weight(.semibold))
                .lineLimit(compact ? 2 : nil)
                .fixedSize(horizontal: false, vertical: !compact)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var take: some View {
        Button { model.take() } label: {
            // The spinner takes the words' place, so the button keeps its width.
            Text(L.Live.take).font(.headline).lineLimit(1).spins(model.taking)
        }
        .buttonStyle(HubFilledButtonStyle())
        .disabled(!model.canTake)
    }
}

/// The words card: the session's title from the hub, as plain text with no prefix of the app's own (the module's words
/// carry their own attribution), or on a screen reached from watch the hub's own line: «Ассистент просит вас
/// вмешаться» after a hand-off (the assistant's speech glyph), «Вы управляете: …» after «Взять управление» (an «i»).
/// Each line is as tall as its own text; in landscape it keeps to two lines.
private struct LiveWordsView: View {
    let words: String?
    let line: LiveControlLine?
    let compact: Bool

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
                        .wraps(compact)
                case .youControl:
                    Text(L.Live.youControl)
                        .font(.subheadline)
                        .wraps(compact)
                case nil:
                    EmptyView()
                }
                if let words, !(compact && line != nil) {
                    Text(verbatim: words)
                        .font(.subheadline)
                        .wraps(compact)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The hub's line when the program behind the screen restarted (the module's `memory` or `crash`) and the screen goes
/// on: the look of the words card's hub lines, with a circular arrow tinted as the hand-off's glyph. VoiceOver reads it
/// as one status line, and says it when it appears or its reason changes.
private struct LiveRestartLine: View {
    let reason: LiveRestartReason
    let compact: Bool

    private var text: LocalizedStringResource {
        switch reason {
        case .memory: L.Live.restartMemory
        case .crash: L.Live.restartCrash
        }
    }

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "arrow.counterclockwise")
                .font(.body)
                .foregroundStyle(Color(.systemOrange))
                .accessibilityHidden(true)
            Text(text)
                .font(.subheadline)
                .wraps(compact)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("live.restart")
        .onAppear { announce() }
        .onChange(of: reason) { announce() }
    }

    private func announce() {
        AccessibilityNotification.Announcement(String(localized: text)).post()
    }
}

private extension Text {
    /// Portrait: as many lines as the text needs; landscape: two at most.
    func wraps(_ compact: Bool) -> some View {
        lineLimit(compact ? 2 : nil).fixedSize(horizontal: false, vertical: !compact)
    }
}

// MARK: The frame's box

/// The box of the frame's aspect, fitted where the picture sits at zoom 1: before the first picture a still box in the
/// last screen's shape (the whole area the first time), and once over, the dim and the card. With a picture and the
/// screen live it is empty and lets every touch through to the zoomable picture under it.
private struct LiveFrameBox: View {
    let model: LiveViewerModel
    let still: Bool
    let moduleName: String
    let close: () -> Void
    @Environment(\.colorScheme) private var scheme

    /// The space around the box (and the picture at zoom 1).
    static let margin: CGFloat = 8

    var body: some View {
        let isEmpty = still || model.frame == nil
        let isOver = !still && model.phase.isOver
        GeometryReader { area in
            let box = aspect.map {
                LiveFrameScrollView.fit(CGSize(width: $0, height: 1), in: area.size, margin: 0)
            } ?? area.size
            content(isEmpty: isEmpty, isOver: isOver)
                .frame(width: box.width, height: box.height)
                .frame(width: area.size.width, height: area.size.height)
        }
        .animation(.easeOut(duration: 0.2), value: isOver)
        // Live with a picture: every touch goes to the zoomable picture under the box.
        .allowsHitTesting(isEmpty || isOver)
    }

    private func content(isEmpty: Bool, isOver: Bool) -> some View {
        ZStack {
            Color.clear
            if isEmpty { Rectangle().fill(Color(.secondarySystemGroupedBackground)) }
            if isOver {
                // A uniform dim over the page: 55 % in light, 85 % in dark (no grey slab around the dark card).
                Color.black.opacity(scheme == .dark ? 0.85 : 0.55)
            }
        }
        .clipShape(.rect(cornerRadius: 8))
        .overlay {
            // The picture draws its own hairline (it zooms with it).
            if isEmpty { RoundedRectangle(cornerRadius: 8).strokeBorder(Color(.separator), lineWidth: 0.5) }
        }
        .overlay {
            if !still, let end = model.phase.end {
                LiveEndCard(end: end, moduleName: moduleName, reopen: { model.reopen() }, close: close)
                    .padding(8)
                    .transition(.opacity)
            }
        }
    }

    /// The page's shape; before it is known the last one's, and nil (all the area) when there was none.
    private var aspect: CGFloat? {
        let known = !still && (model.meta != nil || model.frame != nil)
        return (known ? model.size : model.last?.size).map { CGFloat($0.aspect) }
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
        case .ended, .endedIdle, .gone: L.Live.endedTitle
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
        case .gone: L.Live.goneText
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
        case .done, .expired, .ended, .endedIdle, .gone, .noAccess:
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
        case .ended, .gone: "stop.circle"
        case .idle, .endedIdle: "pause.circle"
        case .noAccess: "lock"
        case .unavailable: "exclamationmark.triangle"
        case .done: "checkmark"
        }
    }
}
