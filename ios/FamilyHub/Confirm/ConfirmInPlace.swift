import HubKit
import SwiftUI

/// A confirmation drawn inside the pairing form's sheet that asked for it (DESIGN.md §8.9, "Confirmation in place";
/// only this sheet's pairing ever gets here, `ConfirmCenter.inPlace`, R5). With no warning it has the compact look:
/// the hub's label of the module, the app's question with the receiver's name («Connect “macbook-pro”?») and the
/// module's title under it, «Matches the scanned code», what the receiver will get, the module's lines, the tinted Face
/// ID button and «Deny»; Face ID starts by itself only under every condition of R8 (`ModuleFormModel.startsFaceID`).
/// Once paired, a check mark and «<name> is connected», and the sheet closes after 1.5 s (with VoiceOver on, a «Done»
/// button instead). Anything else is the confirmation sheet's own content.
struct ConfirmInPlaceView: View {
    let form: ModuleFormModel
    let model: ConfirmSheetModel
    /// Closes the form's sheet.
    let close: () -> Void
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver

    var body: some View {
        Group {
            switch model.phase {
            case .done(.paired(let name)):
                ConnectedView(name: name, voiceOver: voiceOver, close: close)
            case .ready, .working:
                if form.showsCompactPairing, let request = model.request, let trust = request.trust {
                    CompactPairingView(model: model, request: request, trust: trust, scanned: form.scanned)
                } else {
                    ConfirmContent(model: model, close: close)
                }
            default:
                ConfirmContent(model: model, close: close)
            }
        }
        // The values never stay up behind the app switcher or another app.
        .onChange(of: scenePhase) { _, phase in
            if phase != .active { model.hideShown() }
        }
        .task { await startFaceID() }
    }

    /// Face ID once, by itself, when every condition of R8 holds, after the question has been on screen for a moment;
    /// the button stays for the person after a cancel, and nothing starts again.
    private func startFaceID() async {
        #if DEBUG
        if UserDefaults.standard.string(forKey: "fakeNoAutoFaceID") == "YES" { return }
        #endif
        // The question, the receiver's name and what it will get are read first.
        try? await Task.sleep(for: .milliseconds(1200))
        // Asked now: this task's `scenePhase` is the one from when it began.
        guard !Task.isCancelled,
              form.startsFaceID(sceneActive: UIApplication.shared.applicationState == .active, voiceOver: voiceOver,
                                switchControl: UIAccessibility.isSwitchControlRunning)
        else { return }
        form.autoFaceIDStarted()
        await model.approve()
    }
}

/// What the compact pairing shows beyond the app's own sentence.
enum CompactPairing {
    /// The module's title shows only when it says something the app's question («Connect “macbook-pro”?») does not:
    /// compared without quotes and spaces, ignoring case.
    static func showsTitle(_ title: String, question: String) -> Bool {
        let drop = CharacterSet.whitespacesAndNewlines.union(CharacterSet(charactersIn: "«»“”„‟\"'‘’‚‹›"))
        func plain(_ s: String) -> String {
            String(String.UnicodeScalarView(s.unicodeScalars.filter { !drop.contains($0) })).lowercased()
        }
        let t = plain(title)
        return !t.isEmpty && t != plain(question)
    }
}

/// The compact pairing: centred text over two buttons at the bottom.
private struct CompactPairingView: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest
    let trust: ConfirmTrust
    let scanned: Bool

    /// The sheet is the module's own (R1/R5), so its name alone says whose it is; the full « · id» label stays on the
    /// confirmation sheet opened from a push or over another tab.
    private var moduleName: String { request.moduleDisplayName }

    var body: some View {
        VStack(spacing: 0) {
            GeometryReader { geo in
            ScrollView {
                VStack(spacing: 0) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 58))
                        .foregroundStyle(.green)
                        .accessibilityHidden(true)
                    Text(verbatim: moduleName)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .padding(.top, 12)
                        .accessibilityIdentifier("confirm.module")
                    Text(L.Confirm.pairQuestion(trust.name))
                        .font(.title2.bold())
                        .multilineTextAlignment(.center)
                        .padding(.top, 4)
                        .accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("confirm.question")
                    if CompactPairing.showsTitle(request.item.title, question: String(localized: L.Confirm.pairQuestion(trust.name))) {
                        Text(verbatim: request.item.title)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                            .padding(.top, 4)
                            .accessibilityIdentifier("confirm.title")
                    }
                    Label {
                        Text(scanned ? L.Confirm.pairMatchScanned : L.Confirm.pairMatch)
                            .foregroundStyle(.secondary)
                    } icon: {
                        Image(systemName: "checkmark")
                            .font(.subheadline.weight(.bold))
                            .foregroundStyle(.green)
                    }
                    .labelStyle(TightLabel())
                    .font(.subheadline)
                    .padding(.top, 10)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("confirm.pair.match")
                    Text(L.Confirm.pairReceives(trust.name, module: moduleName))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .padding(.top, 8)
                        .accessibilityIdentifier("confirm.pair.receives")
                    if !request.item.lines.isEmpty {
                        Text(verbatim: request.item.lines.joined(separator: "\n"))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                            .padding(.top, 8)
                    }
                    LastMinute(model: model)
                        .padding(.top, 8)
                }
                .padding(.horizontal, 28)
                .padding(.vertical, 20)
                // The text block sits in the middle of the room between the toolbar and the buttons.
                .frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
            .scrollBounceBehavior(.basedOnSize)
            }
            VStack(spacing: 6) {
                Button { Task { await model.approve() } } label: {
                    HStack(spacing: 8) {
                        if model.phase == .working {
                            ProgressView()
                        } else {
                            Image(systemName: "faceid").font(.system(size: 21))
                        }
                        Text(L.Confirm.pairApprove)
                    }
                    .font(.headline)
                    .foregroundStyle(Color.accentColor)
                    .frame(maxWidth: .infinity, minHeight: 50)
                    .contentShape(.capsule)
                }
                .buttonStyle(.plain)
                .glassEffect(.regular.tint(Color.accentColor.opacity(0.22)).interactive(), in: .capsule)
                .disabled(model.phase != .ready)
                .accessibilityIdentifier("confirm.approve")
                Button(role: .destructive) { Task { await model.deny() } } label: {
                    Text(L.Confirm.deny)
                        .font(.body)
                        .foregroundStyle(Color.red)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(model.phase != .ready)
                .accessibilityIdentifier("confirm.deny")
            }
            .dynamicTypeSize(...DynamicTypeSize.accessibility2)
            .padding(.horizontal, 20)
            .padding(.bottom, 14)
        }
    }
}

/// The time left, only in the last minute, in the danger colour (its line is there from the start, so the text above does
/// not move when it shows); at zero an undecided request ends.
private struct LastMinute: View {
    let model: ConfirmSheetModel

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            let left = Int(model.remaining(at: context.date).rounded(.up))
            Text(L.Confirm.expiresIn(String(format: "%d:%02d", left / 60, left % 60)))
                .font(.footnote.monospacedDigit())
                .foregroundStyle(Color.dangerText)
                .opacity(left <= 60 ? 1 : 0)
                .accessibilityHidden(left > 60)
            .onChange(of: left) { _, now in if now == 0 { model.tick() } }
        }
    }
}

/// A paired receiver: the check mark and «<name> is connected»; the sheet closes by itself after 1.5 s, or with
/// VoiceOver on by «Done».
private struct ConnectedView: View {
    let name: String
    let voiceOver: Bool
    let close: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            Spacer(minLength: 0)
            Image(systemName: "checkmark.circle.fill")
                .font(.system(size: 68))
                .foregroundStyle(.green)
                .symbolEffect(.bounce, value: name)
                .accessibilityHidden(true)
            Text(L.Confirm.connected(name))
                .font(.title3.weight(.semibold))
                .multilineTextAlignment(.center)
                .padding(.top, 16)
                .accessibilityIdentifier("confirm.connected")
            Spacer(minLength: 0)
            Spacer(minLength: 0)
            if voiceOver {
                Button { close() } label: { Text(L.Confirm.done).frame(maxWidth: .infinity) }
                    .accentFilledButton()
                    .controlSize(.large)
                    .accessibilityIdentifier("confirm.done")
            }
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .sensoryFeedback(.success, trigger: name)
        .task {
            guard !voiceOver else {
                AccessibilityNotification.Announcement(String(localized: L.Confirm.connected(name))).post()
                return
            }
            try? await Task.sleep(for: .milliseconds(1500))
            guard !Task.isCancelled else { return }
            close()
        }
    }
}

/// An icon and its title 5 pt apart, centred on the title's first line.
private struct TightLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 5) {
            configuration.icon
            configuration.title
        }
    }
}

/// A pairing form's sheet after it was sent, while the module's confirmation is on its way (up to 10 s).
struct ConfirmWaitingView: View {
    var body: some View {
        VStack(spacing: 14) {
            ProgressView().controlSize(.large)
            Text(L.Forms.waiting)
                .font(.body)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("form.waiting")
    }
}
