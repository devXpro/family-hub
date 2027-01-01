import HubKit
import SwiftUI
import UniformTypeIdentifiers

// The tunnel card (mockups FORKS.md, Part T, the owner's picks TA1, TB1, TD2, TE1 and the 24.12 home-network change):
// one page for the family owner's «Интернет семьи» (Семья) and the superadmin's «Туннель хаба» (Управление → Система).
// The same sections; the scope changes the words, the module list, the routes (hub: a badge in the module row with the
// deployer's words; family: a row per session under its module) and the hub's «Туннели семей с ошибкой». Every card is
// on the card grid (P1); no hyphenation anywhere (iD5).

/// What a tunnel page presents over itself, each with its own copy of what it shows.
enum TunnelSheet: Identifiable, Hashable {
    /// T16: the QR scanner.
    case scan
    /// T09: a module's own settings.
    case module(TunnelModule)
    /// T11: the profile.
    case profile(TunnelState)
    /// Every event.
    case events

    var id: String {
        switch self {
        case .scan: "scan"
        case .module(let row): "module." + row.id
        case .profile: "profile"
        case .events: "events"
        }
    }
}

struct TunnelPage: View {
    let scope: TunnelScope
    @State private var model: TunnelModel
    @State private var sheet: TunnelSheet?
    @State private var choosingFile = false

    init(scope: TunnelScope, hub: ActiveHub, app: AppModel?) {
        self.scope = scope
        _model = State(initialValue: TunnelModel(scope: scope, hub: hub, app: app))
    }

    var body: some View {
        // Read more often while the deployer applies a change.
        WholeScreen(screen: .tunnel(scope), poll: .seconds(30),
                    live: model.needsQuickRead ? LiveRead(screen: .tunnel(scope), every: .seconds(3)) : nil) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: bars
                case .whole: if let state = model.state { content(state) }
                }
            }
            .listStyle(.insetGrouped)
            #if DEBUG
            .task(id: phase) { if phase == .whole, let state = model.state { sheet = TunnelDebug.sheet(state) } }
            #endif
        }
        .noHyphenation()
        .navigationTitle(Text(scope == .family ? L.Tunnel.familyTitle : L.Tunnel.hubTitle))
        .navigationBarTitleDisplayMode(.large)
        .sheet(item: $sheet) { which in
            switch which {
            case .scan:
                TunnelScanSheet(choose: {
                    sheet = nil
                    choosingFile = true
                }, read: { conf in
                    sheet = nil
                    Task { await model.upload(conf) }
                })
            case .module(let row):
                TunnelModuleSheet(model: model, opened: row)
            case .profile(let state):
                TunnelProfileSheet(model: model, state: state, replace: { kind in
                    sheet = nil
                    startUpload(kind)
                })
            case .events:
                TunnelEventsSheet(events: model.state?.shownEvents ?? [])
            }
        }
        .fileImporter(isPresented: $choosingFile, allowedContentTypes: TunnelFile.types) { result in
            guard case .success(let url) = result else { return }
            guard let conf = TunnelFile.read(url) else { return model.unreadableFile() }
            Task { await model.upload(conf) }
        }
        .errorAlert($model.error)
        .alert(Text(verbatim: model.notice ?? ""), isPresented: Binding(get: { model.notice != nil },
                                                                        set: { if !$0 { model.notice = nil } })) {
            Button(role: .cancel) { model.notice = nil } label: { Text(L.ok) }
        }
    }

    /// The page's shape: the intro, the status with the profile, the modules, the kill switch and the events.
    @ViewBuilder private var bars: some View {
        Section {} footer: {
            VStack(alignment: .leading, spacing: 10) {
                SkeletonBar(width: 300, height: 10)
                SkeletonBar(width: 220, height: 10)
            }
        }
        Section {
            BarRows(count: 1, lines: 2, ends: true)
            BarRows(count: 1, ends: true, seed: 1)
        }
        Section { BarRows(count: 3, lines: 2, ends: true, seed: 2) } header: { BarHeader() }
        Section { BarRows(count: 1, tile: nil, lines: 2, ends: true, seed: 1) } header: { BarHeader(seed: 1) }
        Section { BarRows(count: 3, tile: 20, lines: 2) } header: { BarHeader(seed: 2) }
    }

    @ViewBuilder private func content(_ state: TunnelState) -> some View {
        if !state.available {
            // T08: only its card, without the intro.
            TunnelNoticeCard(title: L.Tunnel.unavailableTitle, text: L.Tunnel.unavailableText,
                             words: scope == .hub && !state.reason.isEmpty ? state.reason : nil)
        } else {
            Section {} footer: {
                Text(scope == .family ? L.Tunnel.familyIntro : L.Tunnel.hubIntro)
            }
            if state.profile == nil {
                TunnelUploadCard(problems: model.problems, busy: model.uploading, choose: startUpload)
            } else {
                TunnelStatusCard(state: state, model: model, openProfile: { sheet = .profile(state) },
                                 replace: startUpload)
                TunnelModulesSection(state: state, model: model,
                                     afterFootnote: !TunnelFootnote(state).isEmpty) { sheet = .module($0) }
                TunnelGeneralSection(state: state, model: model)
                TunnelEventsSection(state: state) { sheet = .events }
                if scope == .hub, !state.broken.isEmpty {
                    TunnelBrokenSection(state: state, model: model)
                }
            }
        }
    }

    /// The upload menu's choice: a file, or the camera.
    private func startUpload(_ kind: TunnelUploadKind) {
        switch kind {
        case .file: choosingFile = true
        case .scan: sheet = .scan
        }
    }
}

/// «Выбрать файл» or «Сканировать код».
enum TunnelUploadKind { case file, scan }

/// The profile's file: a .conf is plain text; anything else that reads as UTF-8 text is offered to the hub, which
/// says what is wrong with it.
enum TunnelFile {
    static let types: [UTType] = [UTType(filenameExtension: "conf") ?? .data, .plainText, .data]

    /// The text of the file (at most 64 KB), nil when it is no UTF-8 text.
    static func read(_ url: URL) -> String? {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard let handle = try? FileHandle(forReadingFrom: url) else { return nil }
        defer { try? handle.close() }
        guard let data = try? handle.read(upToCount: 64 * 1024) else { return nil }
        return text(data)
    }

    static func text(_ data: Data) -> String? {
        guard !data.isEmpty, !data.contains(0), let s = String(data: data, encoding: .utf8) else { return nil }
        return s
    }
}

// MARK: The upload and notice cards

/// The upload menu: «Выбрать файл» · «Сканировать код» (the camera only where it can scan, or with `-fakeScan`).
struct TunnelUploadMenu<Label: View>: View {
    let choose: (TunnelUploadKind) -> Void
    @ViewBuilder let label: Label

    var body: some View {
        Menu {
            Button { choose(.file) } label: {
                SwiftUI.Label { Text(L.Tunnel.uploadFile) } icon: { Image(systemName: "doc") }
            }
            .accessibilityIdentifier("tunnel.upload.file")
            if FieldScan.isOffered {
                Button { choose(.scan) } label: {
                    SwiftUI.Label { Text(L.Tunnel.uploadScan) } icon: { Image(systemName: "qrcode.viewfinder") }
                }
                .accessibilityIdentifier("tunnel.upload.scan")
            }
        } label: {
            label
        }
    }
}

/// T01, T02: the empty state's only card, centred: the router on a neutral tile, what to do on the router, and the
/// upload. After a refused upload the problems come first, in a red-tinted box, and the action under them is the
/// tinted «Загрузить другой профиль»; the box and the button share the width and edges, 16 inside the card (P5).
struct TunnelUploadCard: View {
    let problems: [TunnelProblem]?
    let busy: Bool
    let choose: (TunnelUploadKind) -> Void

    var body: some View {
        Section {
            VStack(spacing: 0) {
                NeutralTile(symbol: "wifi.router")
                Text(L.Tunnel.emptyTitle)
                    .font(.headline)
                    .multilineTextAlignment(.center)
                    .padding(.top, 12)
                Text(L.Tunnel.emptyText)
                    .font(.subheadline)
                    .foregroundStyle(Color.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 4)
                if let problems {
                    TunnelProblemsBox(problems: problems)
                        .padding(.top, 16)
                }
                TunnelUploadMenu(choose: choose) {
                    HStack(spacing: 8) {
                        if busy {
                            ProgressView()
                        } else {
                            Image(systemName: "arrow.up.doc")
                        }
                        Text(problems == nil ? L.Tunnel.upload : L.Tunnel.uploadAnother)
                    }
                    .font(.headline)
                }
                .menuStyle(.button)
                .buttonStyle(TunnelUploadButtonStyle(tinted: problems != nil))
                .disabled(busy)
                .accessibilityIdentifier("tunnel.upload")
                .padding(.top, 16)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 12)
        } footer: {
            Text(L.Tunnel.emptyFootnote)
        }
    }
}

/// The upload button: filled at first, tinted once the problems lead (iD4, iD7).
struct TunnelUploadButtonStyle: ButtonStyle {
    let tinted: Bool

    func makeBody(configuration: Configuration) -> some View {
        Group {
            if tinted {
                HubTintedButtonStyle(fill: true, height: 50).makeBody(configuration: configuration)
            } else {
                HubFilledButtonStyle(fill: true, height: 50).makeBody(configuration: configuration)
            }
        }
    }
}

/// A refused upload's problems: a red-tinted box, the title with its glyph, a line per problem.
struct TunnelProblemsBox: View {
    let problems: [TunnelProblem]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label { Text(L.Tunnel.problemsTitle) } icon: { Image(systemName: "exclamationmark.circle") }
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.dangerText)
            ForEach(Array(problems.enumerated()), id: \.offset) { _, problem in
                Text(verbatim: TunnelProblemWords.line(problem))
                    .font(.subheadline)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(Color.hub(light: 0xFF3B30, dark: 0xFF453A, lightAlpha: 0.08, darkAlpha: 0.16),
                    in: .rect(cornerRadius: 12, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("tunnel.problems")
    }
}

/// A glyph on the neutral fill, the web's empty-state tile.
struct NeutralTile: View {
    let symbol: String

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: 26, weight: .medium))
            .foregroundStyle(Color.secondary)
            .frame(width: 56, height: 56)
            .background(Color(.tertiarySystemFill), in: .rect(cornerRadius: 14, style: .continuous))
            .accessibilityHidden(true)
    }
}

/// T08: «Туннели недоступны», centred as the empty card; the hub card adds the deployer's reason in mono.
struct TunnelNoticeCard: View {
    let title: LocalizedStringResource
    let text: LocalizedStringResource
    var words: String?

    var body: some View {
        Section {
            VStack(spacing: 0) {
                NeutralTile(symbol: "wifi.router")
                Text(title).font(.headline).padding(.top, 12)
                Text(text)
                    .font(.subheadline)
                    .foregroundStyle(Color.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 4)
                if let words {
                    Text(verbatim: words)
                        .font(.footnote.monospaced())
                        .foregroundStyle(Color.secondary)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 6)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 12)
            .accessibilityElement(children: .combine)
        }
    }
}

// MARK: TB1: the status card

extension TabTone {
    /// A status tile's colour (D2): working green, down orange, an error red, waiting grey.
    var tileColor: Color {
        switch self {
        case .success: Color.hub(light: 0x34C759, dark: 0x30D158)
        case .warning: Color.hub(light: 0xFF9500, dark: 0xFF9F0A)
        case .danger: Color.danger
        case .neutral, .accent: Color(tile: .gray)
        }
    }
}

/// One card, one container (P1, P4): the status row (the 30 pt tile, the title in semibold, «Проверить» or the
/// spinner on the tile's axis, the subtitle and the hub's deployer words at 58), «Заменить профиль» when the profile
/// failed, «Профиль» on a grey document tile; separators at 58. The footnote says when the router answered or what to
/// check, and the hub's warnings; a state without one has no footnote slot at all.
struct TunnelStatusCard: View {
    let state: TunnelState
    let model: TunnelModel
    let openProfile: () -> Void
    let replace: (TunnelUploadKind) -> Void

    var body: some View {
        let look = TunnelLook(state)
        let footnote = TunnelFootnote(state)
        // A new profile is on its way to the hub.
        let busy = look.busy || model.uploading
        let rows = VStack(spacing: 0) {
            CardGridRow(leading: true, detail: true, trailing: busy || look.checks) {
                IconTile(symbol: look.symbol, color: look.tone.tileColor)
                Text(verbatim: look.title)
                    .font(.body.weight(.semibold))
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 4) {
                    MetaLine(parts: look.parts.map { .text($0) }, maxLines: nil)
                        .font(.subheadline)
                        .foregroundStyle(Color.secondary)
                    if let words = look.deployerWords {
                        Text(verbatim: words)
                            .font(.footnote.monospaced())
                            .foregroundStyle(Color.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if busy {
                    ProgressView().frame(minHeight: 44)
                } else if look.checks {
                    Button { Task { await model.check() } } label: {
                        ZStack {
                            Text(L.Tunnel.check).font(.body.weight(.semibold)).opacity(model.checking ? 0 : 1)
                            if model.checking { ProgressView() }
                        }
                        .frame(minHeight: 44)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.borderless)
                    .disabled(model.checking)
                    .accessibilityIdentifier("tunnel.check")
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("tunnel.status")
            if look.replaces {
                CardSeparator()
                TunnelReplaceRow(choose: replace)
            }
            CardSeparator()
            TunnelProfileRow(profile: state.profile, open: openProfile)
        }
        if footnote.isEmpty {
            Section { rows.cardContainer() }
        } else {
            Section { rows.cardContainer() } footer: { TunnelFootnoteView(footnote: footnote) }
        }
    }
}

/// The footnote's lines; the hub's warning line has the filled ⚠ before it (R4a m9) and the warning colour.
struct TunnelFootnoteView: View {
    let footnote: TunnelFootnote

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(footnote.lines.enumerated()), id: \.offset) { _, parts in
                MetaLine(parts: parts.map { .text($0) }, maxLines: nil)
            }
            if !footnote.warning.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 4) {
                    Image(systemName: "exclamationmark.triangle.fill").imageScale(.small).accessibilityHidden(true)
                    MetaLine(parts: footnote.warning.map { .text($0) }, maxLines: nil)
                }
                .foregroundStyle(Color.warningText)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("tunnel.footnote")
    }
}

/// «Заменить профиль»: an accent row, the upload glyph in the leading column, text at 58; it opens the upload menu.
struct TunnelReplaceRow: View {
    let choose: (TunnelUploadKind) -> Void

    var body: some View {
        TunnelUploadMenu(choose: choose) {
            CardGridRow(leading: true, detail: false, trailing: false) {
                Image(systemName: "arrow.up.doc")
                    .font(.system(size: 20))
                    .foregroundStyle(Color.accentColor)
                Text(L.Tunnel.replace).foregroundStyle(Color.accentColor)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("tunnel.replace")
    }
}

/// «Профиль»: a grey 30 pt tile with the document glyph (the «Загружен профиль» event's), the word at 58, the router's
/// name in mono at the subheadline size on the title's baseline, and the chevron on the right edge.
struct TunnelProfileRow: View {
    let profile: TunnelProfile?
    let open: () -> Void

    var body: some View {
        Button(action: open) {
            CardGridRow(leading: true, detail: false, trailing: true, trailingOnBaseline: true) {
                IconTile(symbol: "doc.fill", color: Color(tile: .gray))
                Text(L.Tunnel.profileRow).foregroundStyle(Color.primary)
                HStack(spacing: 8) {
                    Text(verbatim: profile?.endpointHost ?? "")
                        .font(.subheadline.monospaced())
                        .foregroundStyle(Color.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    // The value's baseline goes on the title's; the chevron gives the stack no baseline of its own.
                    RowChevron()
                        .alignmentGuide(.firstTextBaseline) { $0[.bottom] + 1000 }
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("tunnel.profile")
    }
}

// MARK: «Через туннель»

/// One card, one container (P1, P2): each module row, and right under a family's module its sessions as ordinary rows
/// of the same card (no nesting); separators at 58.
struct TunnelModulesSection: View {
    let state: TunnelState
    let model: TunnelModel
    /// The status card above has a footnote: the header keeps 27 pt from it.
    var afterFootnote = false
    let open: (TunnelModule) -> Void

    var body: some View {
        if !state.modules.isEmpty {
            Section {
                VStack(spacing: 0) {
                    ForEach(Array(state.modules.enumerated()), id: \.element.id) { i, row in
                        if i > 0 { CardSeparator() }
                        TunnelModuleRow(row: row, scope: state.scope, model: model) { open(row) }
                        if state.scope == .family, row.on {
                            ForEach(Array(row.sessions.enumerated()), id: \.offset) { _, session in
                                CardSeparator()
                                TunnelSessionRow(session: session)
                            }
                        }
                    }
                }
                .cardContainer()
            } header: {
                Text(L.Tunnel.modulesHeader).headerAfterFootnote(afterFootnote)
            } footer: {
                Text(state.scope == .family ? L.Tunnel.modulesFooterFamily : L.Tunnel.modulesFooterHub)
            }
        }
    }
}

/// A module on the grid: its tile (never dimmed) and its name; under it at 58 the summary with «свой режим», and on the
/// hub the route badge with the deployer's words in mono; «•••» (the module's sheet) and the switch on the right edge.
/// A tap on the tile or the name opens the sheet too. A tick that would end the module's running sessions asks first
/// (T17's question, in a popover at the switch).
struct TunnelModuleRow: View {
    let row: TunnelModule
    let scope: TunnelScope
    let model: TunnelModel
    let open: () -> Void
    /// The tick a tap asks about while the question is up.
    @State private var asking: Bool?

    private var summary: [String] { TunnelRowWords.summary(row) }
    private var route: TunnelRoute?? { scope == .hub && row.on ? .some(row.route) : .none }
    private var hasDetail: Bool { !summary.isEmpty || route != nil }

    var body: some View {
        CardGridRow(leading: true, detail: hasDetail, trailing: true) {
            Button(action: open) { ModuleTileView(id: row.id, size: .row) }
                .buttonStyle(.plain)
                .accessibilityHidden(true)
            Button(action: open) {
                Text(verbatim: row.shownName)
                    .foregroundStyle(Color.primary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            if hasDetail {
                VStack(alignment: .leading, spacing: 4) {
                    if !summary.isEmpty {
                        MetaLine(parts: summary.map { .text($0) } + (TunnelRowWords.badge(row).map { [.badge($0)] } ?? []),
                                 maxLines: nil)
                    }
                    if let route {
                        MetaLine(parts: [.badge(TunnelRowWords.route(route))], maxLines: nil)
                        if let words = route?.error, !words.isEmpty, route?.state == .error {
                            Text(verbatim: words)
                                .font(.caption.monospaced())
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                .font(.subheadline)
                .foregroundStyle(Color.secondary)
            }
            HStack(spacing: 0) {
                Button(action: open) {
                    Image(systemName: "ellipsis")
                        .font(.system(size: 17, weight: .medium))
                        .foregroundStyle(Color.label2)
                        .frame(width: 36, height: 44)
                        .contentShape(Rectangle().inset(by: -4))
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(Text(L.Tunnel.moreLabel(row.shownName)))
                .accessibilityIdentifier("tunnel.more.\(row.id)")
                if model.saving.contains(row.id) {
                    ProgressView().frame(width: 51, height: 31).padding(.trailing, 2)
                } else {
                    Toggle(isOn: Binding(get: { row.on }, set: { on in
                        let update = TunnelModuleUpdate(on: on, killSwitch: row.killSwitch, lan: row.lan)
                        if TunnelQuestions.asksFirst(update, row) {
                            asking = on
                        } else {
                            send(on)
                        }
                    })) { Text(verbatim: row.shownName) }
                        .cardSwitch()
                        .disabled(!row.eligible && !row.on)
                        .accessibilityIdentifier("tunnel.module.\(row.id)")
                        .question(isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } })) {
                            let words = TunnelQuestions.endSessions(row)
                            return Question(title: words.title, message: words.text,
                                            action: String(localized: L.Tunnel.confirmEndButton)) {
                                if let on = asking { send(on) }
                                asking = nil
                            } cancel: {
                                asking = nil
                            }
                        }
                }
            }
        }
        .accessibilityElement(children: .contain)
    }

    private func send(_ on: Bool) {
        Task { await model.setModule(row, TunnelModuleUpdate(on: on, killSwitch: row.killSwitch, lan: row.lan)) }
    }
}

/// A family's session, an ordinary row of the card (P2): the person's circle (30), the name at 58, the route under it
/// as a tinted badge; no trailing control.
struct TunnelSessionRow: View {
    let session: TunnelSession

    var body: some View {
        CardGridRow(leading: true, detail: true, trailing: false) {
            AvatarView(id: session.person, name: session.name, colorIndex: session.color)
            Text(verbatim: session.name.isEmpty ? "—" : session.name)
            MetaLine(parts: [.badge(TunnelRowWords.route(session.route))], maxLines: nil)
                .font(.subheadline)
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: «Для всех сервисов»

/// One card without a leading column (text and separators at 16): the kill switch only (24.12), centred on its text
/// however long the description runs, as «Уведомления и звонки».
struct TunnelGeneralSection: View {
    let state: TunnelState
    let model: TunnelModel
    /// The value a tap asks about while the question is up (it would end the sessions of the rows that follow it).
    @State private var asking: Bool?

    var body: some View {
        Section {
            CardGridRow(leading: false, detail: true, trailing: true, column: false, titleLineFromFour: false) {
                Text(L.Tunnel.killSwitch)
                Text(state.scope == .hub ? L.Tunnel.killSwitchTextHub : L.Tunnel.killSwitchText)
                    .font(.subheadline)
                    .foregroundStyle(Color.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if model.savingKillSwitch {
                    ProgressView().frame(width: 51, height: 31).padding(.trailing, 2)
                } else {
                    Toggle(isOn: Binding(get: { state.killSwitch }, set: { on in
                        if TunnelQuestions.endedByGeneralKillSwitch(state, on).isEmpty {
                            Task { await model.setKillSwitch(on) }
                        } else {
                            asking = on
                        }
                    })) { Text(L.Tunnel.killSwitch) }
                        .cardSwitch()
                        .accessibilityIdentifier("tunnel.killswitch")
                        .question(isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } })) {
                            let words = TunnelQuestions.endSessions(
                                TunnelQuestions.endedByGeneralKillSwitch(state, asking ?? !state.killSwitch))
                            return Question(title: words.title, message: words.text,
                                            action: String(localized: L.Tunnel.confirmEndButton)) {
                                if let on = asking { Task { await model.setKillSwitch(on) } }
                                asking = nil
                            } cancel: {
                                asking = nil
                            }
                        }
                }
            }
            .accessibilityElement(children: .contain)
            .cardContainer()
        } header: {
            // Right under the modules card's footnote.
            Text(state.scope == .hub ? L.Tunnel.generalHeaderHub : L.Tunnel.generalHeader).headerAfterFootnote()
        }
    }
}

// MARK: «События»

/// The last three events and «Все события (N)» at 58; separators at 58.
struct TunnelEventsSection: View {
    let state: TunnelState
    let openAll: () -> Void

    var body: some View {
        let events = state.shownEvents
        if !events.isEmpty {
            Section {
                TunnelEventRows(events: Array(events.prefix(3)), more: events.count > 3 ? events.count : nil,
                                openAll: openAll)
                    .cardContainer()
            } header: {
                Text(L.Tunnel.eventsHeader)
            }
        }
    }
}

/// The rows of an events card (the page's and the sheet's).
struct TunnelEventRows: View {
    let events: [TunnelEvent]
    var more: Int?
    var openAll: () -> Void = {}

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(events.enumerated()), id: \.offset) { i, event in
                if i > 0 { CardSeparator() }
                TunnelEventRow(event: event)
            }
            if let more {
                CardSeparator()
                Button(action: openAll) {
                    CardGridRow(leading: false, detail: false, trailing: true) {
                        Text(L.Tunnel.allEvents(more)).foregroundStyle(Color.primary)
                        RowChevron()
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("tunnel.events.all")
            }
        }
    }
}

/// An event: a filled status circle of 20 pt (done green, attention orange, the profile grey), the words and the time
/// under them («сегодня, 09:41»).
struct TunnelEventRow: View {
    let event: TunnelEvent

    var body: some View {
        CardGridRow(leading: true, detail: event.at != nil, trailing: false) {
            Image(systemName: symbol)
                .font(.system(size: 20))
                .foregroundStyle(color)
                .accessibilityHidden(true)
            Text(verbatim: event.words ?? "")
                .fixedSize(horizontal: false, vertical: true)
            if let at = event.at {
                Text(verbatim: TunnelFormat.eventTime(at))
                    .font(.subheadline)
                    .foregroundStyle(Color.secondary)
                    .monospacedDigit()
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var symbol: String {
        switch event.kind {
        case .restored: "checkmark.circle.fill"
        case .downBlocked, .downDirect: "exclamationmark.circle.fill"
        default: "doc.circle.fill"
        }
    }

    private var color: Color {
        switch event.kind {
        case .restored: TabTone.success.tileColor
        case .downBlocked, .downDirect: TabTone.warning.tileColor
        default: Color(tile: .gray)
        }
    }
}

// MARK: The hub: families' broken tunnels

/// One card without a leading column: the family's code in mono, the error under it, a tinted red «Удалить» (step-up);
/// separators at 16.
struct TunnelBrokenSection: View {
    let state: TunnelState
    let model: TunnelModel

    var body: some View {
        Section {
            VStack(spacing: 0) {
                ForEach(Array(state.broken.enumerated()), id: \.element.id) { i, item in
                    if i > 0 { CardSeparator(column: false) }
                    CardGridRow(leading: false, detail: true, trailing: true, column: false) {
                        Text(verbatim: item.account).font(.body.monospaced())
                        Text(verbatim: TunnelProblemWords.broken(item.error))
                            .font(.subheadline)
                            .foregroundStyle(Color.secondary)
                        if model.removingBroken.contains(item.account) {
                            ProgressView().frame(minHeight: 32)
                        } else {
                            Button(role: .destructive) { Task { await model.removeBroken(item.account) } } label: {
                                Text(L.Tunnel.brokenRemove).font(.subheadline.weight(.semibold))
                            }
                            .buttonStyle(HubTintedButtonStyle(danger: true, height: 32))
                            .accessibilityIdentifier("tunnel.broken.\(item.account)")
                        }
                    }
                    .accessibilityElement(children: .contain)
                }
            }
            .cardContainer()
        } header: {
            Text(L.Tunnel.brokenHeader)
        } footer: {
            Text(L.Tunnel.brokenFooter)
        }
    }
}

// MARK: The entry rows (TA1★, T15)

/// «Интернет семьи» on Семья (the second row of the «Уведомления и звонки» card) and «Туннель хаба» in Управление →
/// Система: a pink tile with the router, the title, and at its end the state's dot and words (no dot for «Не
/// настроен» and «Недоступен»). Before the first read it shows no value.
struct TunnelEntryRow: View {
    let scope: TunnelScope
    let phase: TunnelPhase

    var body: some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: "wifi.router.fill", color: Color(tile: .pink))
            Text(scope == .family ? L.Tunnel.familyTitle : L.Tunnel.hubTitle)
            Spacer(minLength: 8)
            let entry = TunnelEntry(phase)
            HStack(spacing: 6) {
                if let tone = entry.tone {
                    Circle().fill(tone.tileColor).frame(width: 8, height: 8).accessibilityHidden(true)
                }
                Text(verbatim: entry.text).foregroundStyle(Color.secondary)
            }
        }
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier(scope == .family ? "tunnel.entry.family" : "tunnel.entry.hub")
    }
}
