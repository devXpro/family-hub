import AVFoundation
import HubKit
import SwiftUI
import VisionKit

// The tunnel card's sheets (FORKS Part T): a module's own settings (T09, TD2★, with the 24.12 «Домашняя сеть» switch;
// T10 its step-up; T17 the question before a change that ends sessions), the profile with its removal (T11, T12),
// every event, and the QR scanner of «Загрузить профиль» (T16). Every sheet is opaque (iD7) with no hyphenation (iD5).

/// iD7: an information sheet's bar: ✕ on the left, the centred title, «Готово» on the right (or only ✕).
struct TunnelSheetFrame<Content: View>: View {
    @Environment(\.dismiss) private var dismiss
    let title: Text
    var done = true
    @ViewBuilder let content: Content

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(role: .close) { dismiss() }
                            .accessibilityIdentifier("tunnel.sheet.close")
                    }
                    if done {
                        ToolbarItem(placement: .confirmationAction) {
                            Button(role: .confirm) { dismiss() } label: { Text(L.Admin.done) }
                                .accessibilityIdentifier("tunnel.sheet.done")
                        }
                    }
                }
        }
        .noHyphenation()
        .presentationBackground(Color(.systemGroupedBackground))
    }
}

// MARK: T09, T10, T17: a module's own settings

/// TD2★: «При обрыве туннеля» as a checkmark list of three rows, each with a line saying what it does, the sessions
/// footer under it; then the module's «Домашняя сеть» switch, off by default: on asks for the step-up (the hub's
/// sheet names the module), off closes at once. A kill-switch change while the module's sessions run asks first in a
/// popover at the tapped row (T17); the home network ends no session, so it never asks.
struct TunnelModuleSheet: View {
    let model: TunnelModel
    let moduleID: String
    /// The kill-switch value a tap asks about while the question is up (`.some(nil)`: the default).
    @State private var asking: Bool??

    private var row: TunnelModule? { model.state?.modules.first { $0.id == moduleID } }

    var body: some View {
        TunnelSheetFrame(title: Text(L.Tunnel.overrideTitle(row?.shownName ?? ""))) {
            List {
                if let row {
                    killSwitchSection(row)
                    lanSection(row)
                }
            }
            .disabled(model.saving.contains(moduleID))
            // A launch-time sheet opens before the page's first read: stage once the row is there.
            .task(id: row == nil) { await TunnelDebug.stageSheet(self.row) { asking = $0 } }
        }
        .presentationDetents([.large])
    }

    private func killSwitchSection(_ row: TunnelModule) -> some View {
        let options: [(value: Bool?, title: LocalizedStringResource, text: LocalizedStringResource, id: String)] = [
            (nil, row.defaultKillSwitch.value ? L.Tunnel.defaultBlock : L.Tunnel.defaultDirect,
             row.defaultKillSwitch.source == .module ? L.Tunnel.sourceModule : L.Tunnel.sourceTunnel, "default"),
            (true, L.Tunnel.optBlock, L.Tunnel.optBlockText, "block"),
            (false, L.Tunnel.optDirect, L.Tunnel.optDirectText, "direct"),
        ]
        return Section {
            ForEach(options, id: \.id) { option in
                let asked = asking == .some(option.value)
                Button {
                    pick(option.value, row)
                } label: {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(option.title).foregroundStyle(Color.primary)
                            Text(option.text)
                                .font(.subheadline)
                                .foregroundStyle(Color.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        Spacer(minLength: 8)
                        if row.killSwitch == option.value {
                            Image(systemName: "checkmark")
                                .fontWeight(.semibold)
                                .foregroundStyle(Color.accentColor)
                                .accessibilityHidden(true)
                        }
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(row.killSwitch == option.value ? .isSelected : [])
                .accessibilityIdentifier("tunnel.override.\(option.id)")
                // The row asked about keeps its highlight while the question is up.
                .listRowBackground(asked ? Color(.systemFill) : Color(.secondarySystemGroupedBackground))
                .question(isPresented: Binding(get: { asked }, set: { if !$0, asked { asking = nil } })) {
                    let words = TunnelQuestions.endSessions(row)
                    return Question(title: words.title, message: words.text,
                                    action: String(localized: L.Tunnel.confirmEndButton)) {
                        let value = asking ?? nil
                        asking = nil
                        send(row, killSwitch: value)
                    } cancel: {
                        asking = nil
                    }
                }
            }
        } header: {
            Text(L.Tunnel.overrideDrops)
        } footer: {
            Text(L.Tunnel.overrideFooter)
        }
    }

    private func lanSection(_ row: TunnelModule) -> some View {
        Section {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(L.Tunnel.lanTitle)
                    Text(L.Tunnel.lanText(row.shownName))
                        .font(.subheadline)
                        .foregroundStyle(Color.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if model.saving.contains(row.id) {
                    ProgressView()
                }
                Toggle(isOn: Binding(get: { row.lan }, set: { on in
                    Task { await model.setModule(row, TunnelModuleUpdate(on: row.on, killSwitch: row.killSwitch, lan: on)) }
                })) { Text(L.Tunnel.lanTitle) }
                    .labelsHidden()
                    .accessibilityIdentifier("tunnel.override.lan")
            }
            .padding(.vertical, 4)
        }
    }

    private func pick(_ value: Bool?, _ row: TunnelModule) {
        guard value != row.killSwitch else { return }
        let update = TunnelModuleUpdate(on: row.on, killSwitch: value, lan: row.lan)
        if TunnelQuestions.asksFirst(update, row) {
            asking = .some(value)
        } else {
            send(row, killSwitch: value)
        }
    }

    private func send(_ row: TunnelModule, killSwitch: Bool?) {
        Task { await model.setModule(row, TunnelModuleUpdate(on: row.on, killSwitch: killSwitch, lan: row.lan)) }
    }
}

// MARK: T11, T12: the profile and its removal

struct TunnelProfileSheet: View {
    let model: TunnelModel
    let replace: (TunnelUploadKind) -> Void
    @State private var removing = TunnelDebug.asksRemove
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        // Nothing to save here: only ✕.
        TunnelSheetFrame(title: Text(L.Tunnel.profileSheetTitle), done: false) {
            List {
                if let state = model.state, let p = state.profile {
                    Section {
                        // One container, no leading column: labels at 16, values on the right edge, separators at 16.
                        VStack(spacing: 0) {
                            fact(L.Tunnel.factRouter, p.endpoint, mono: true)
                            CardSeparator(column: false)
                            fact(L.Tunnel.factAddress, p.shortAddress, mono: true)
                            CardSeparator(column: false)
                            fact(L.Tunnel.factKey, p.peerFingerprint, mono: true)
                            CardSeparator(column: false)
                            fact(L.Tunnel.factPSK, String(localized: p.presharedKey ? L.Tunnel.yes : L.Tunnel.no))
                            if let at = p.uploadedAt {
                                CardSeparator(column: false)
                                fact(L.Tunnel.factUploaded, TunnelFormat.eventTime(at))
                            }
                        }
                        .cardContainer()
                    }
                    let notes = p.warnings.compactMap { TunnelProblemWords.warning($0.code) }
                    if !notes.isEmpty {
                        Section {
                            // The orange ⚠ (20) in the leading column, the words at 58 (R5 §8).
                            VStack(spacing: 0) {
                                ForEach(Array(notes.enumerated()), id: \.offset) { i, note in
                                    if i > 0 { CardSeparator() }
                                    CardGridRow(leading: true, detail: false, trailing: false) {
                                        Image(systemName: "exclamationmark.triangle.fill")
                                            .font(.system(size: 20))
                                            .foregroundStyle(TabTone.warning.tileColor)
                                            .accessibilityHidden(true)
                                        Text(verbatim: note).fixedSize(horizontal: false, vertical: true)
                                    }
                                }
                            }
                            .cardContainer()
                        } header: {
                            Text(L.Tunnel.warningsHeader)
                        }
                    }
                    Section {
                        TunnelReplaceRow(choose: replace).cardContainer()
                    } footer: {
                        Text(L.Tunnel.replaceFootnote)
                    }
                    Section {
                        Button(role: .destructive) { removing = true } label: {
                            HStack {
                                Spacer()
                                if model.removing { ProgressView() } else { Text(L.Tunnel.remove) }
                                Spacer()
                            }
                        }
                        .disabled(model.removing)
                        .accessibilityIdentifier("tunnel.remove")
                        // iD5: the question in a 300 pt popover at the button.
                        .question(isPresented: $removing) {
                            Question(title: String(localized: L.Tunnel.removeTitle),
                                     message: TunnelQuestions.removeText(state),
                                     action: String(localized: L.Tunnel.removeButton)) {
                                removing = false
                                Task {
                                    await model.remove()
                                    if model.state?.profile == nil { dismiss() }
                                }
                            } cancel: {
                                removing = false
                            }
                        }
                    }
                }
            }
        }
        .presentationDetents([.large])
    }

    /// A fact on the grid: the label at 16, the value on the right edge.
    private func fact(_ label: LocalizedStringResource, _ value: String, mono: Bool = false) -> some View {
        CardGridRow(leading: false, detail: false, trailing: true, column: false) {
            Text(label)
            Text(verbatim: value)
                .font(mono ? .body.monospaced() : .body)
                .foregroundStyle(Color.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: Every event

struct TunnelEventsSheet: View {
    let events: [TunnelEvent]

    var body: some View {
        TunnelSheetFrame(title: Text(L.Tunnel.eventsSheetTitle)) {
            List {
                Section { TunnelEventRows(events: events).cardContainer() }
            }
        }
        .presentationDetents([.medium, .large])
    }
}

// MARK: T16: the scanner

/// The scan layout of the app's pairing forms: a viewfinder with corner brackets, what to point at, and the way to a
/// file instead. The first QR code read is the profile's text: it goes to the hub (with the step-up). DEBUG `-fakeScan`
/// stands in for the camera (the simulator has none): a tap on the viewfinder reads the fake text.
struct TunnelScanSheet: View {
    let choose: () -> Void
    let read: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var access = CameraAccess.current
    @State private var done = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 0) {
                    viewfinder
                        .frame(height: 300)
                        .frame(maxWidth: .infinity)
                        .clipShape(RoundedRectangle(cornerRadius: 24, style: .continuous))
                        .overlay { ScanBrackets().allowsHitTesting(false) }
                        .padding(.horizontal, 20)
                    Text(L.Forms.scanTitle)
                        .font(.headline)
                        .multilineTextAlignment(.center)
                        .padding(.top, 20)
                        .padding(.horizontal, 24)
                        .accessibilityAddTraits(.isHeader)
                    Text(L.Tunnel.scanHint)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .padding(.top, 6)
                        .padding(.horizontal, 24)
                    Button(action: choose) {
                        Label { Text(L.Tunnel.uploadFile) } icon: { Image(systemName: "doc") }
                            .font(.subheadline.weight(.semibold))
                            .frame(minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .padding(.top, 8)
                    .accessibilityIdentifier("tunnel.scan.file")
                }
                .padding(.top, 4)
                .padding(.bottom, 16)
            }
            .scrollBounceBehavior(.basedOnSize)
            .navigationTitle(Text(L.Tunnel.uploadScan))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(role: .close) { dismiss() }
                }
            }
        }
        .noHyphenation()
        .presentationDetents([.height(560), .large])
        .presentationBackground(Color(.systemGroupedBackground))
        .task {
            guard FieldScan.fakeText == nil, access == .notDetermined else { return }
            access = await AVCaptureDevice.requestAccess(for: .video) ? .allowed : .denied
        }
    }

    @ViewBuilder private var viewfinder: some View {
        if let fake = FieldScan.fakeText {
            FakeViewfinder { take(TunnelDebug.scanned(fake)) }
        } else if access == .allowed {
            QRScannerView(highlights: false) { take($0) }
                .accessibilityLabel(Text(L.Forms.scanViewfinder))
        } else {
            ZStack {
                Color.black
                if access == .denied || access == .restricted {
                    Text(L.cameraDeniedTitle)
                        .font(.footnote)
                        .foregroundStyle(.white)
                        .multilineTextAlignment(.center)
                        .padding(24)
                }
            }
        }
    }

    private func take(_ code: String) {
        guard !done else { return }
        done = true
        read(code)
    }
}
