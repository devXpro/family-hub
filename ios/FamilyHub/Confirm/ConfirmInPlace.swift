import HubKit
import SwiftUI

/// A confirmation drawn inside the form's sheet that asked for it (DESIGN.md §8.9, "Confirmation in place"): a pairing
/// whose key is the code entered here has the compact look (the seal, the module's question, «Matches the scanned
/// code», the module's lines, the tinted Face ID button and «Deny»), and Face ID starts by itself when it may
/// (`ConfirmSheetModel.startsFaceID`). Once paired, a check mark and «<name> is connected», and the sheet closes after
/// 1.5 s (with VoiceOver on, a «Done» button instead). Anything else is the confirmation sheet's own content.
struct ConfirmInPlaceView: View {
    let model: ConfirmSheetModel
    /// The code went in by the camera.
    let scanned: Bool
    /// Closes the form's sheet.
    let close: () -> Void
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @State private var autoStarted = false

    var body: some View {
        Group {
            switch model.phase {
            case .done(.paired(let name)):
                ConnectedView(name: name, voiceOver: voiceOver, close: close)
            case .ready, .working:
                if model.isCompactPairing, let request = model.request {
                    CompactPairingView(model: model, request: request, scanned: scanned)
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
        .task(id: scenePhase) { await startFaceID() }
    }

    /// Face ID once, by itself, when every condition holds; the button stays for the person after a cancel.
    private func startFaceID() async {
        #if DEBUG
        if UserDefaults.standard.string(forKey: "fakeNoAutoFaceID") == "YES" { return }
        #endif
        guard !autoStarted,
              model.startsFaceID(ownSubmit: true, sceneActive: scenePhase == .active, voiceOver: voiceOver)
        else { return }
        autoStarted = true
        // The sheet finishes turning first, so the system's Face ID sits over a settled screen.
        try? await Task.sleep(for: .milliseconds(450))
        guard !Task.isCancelled, scenePhase == .active else {
            autoStarted = false
            return
        }
        await model.approve()
    }
}

/// The compact pairing: centred text over two buttons at the bottom.
private struct CompactPairingView: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest
    let scanned: Bool

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(spacing: 0) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 58))
                        .foregroundStyle(.green)
                        .accessibilityHidden(true)
                    Text(verbatim: request.item.title)
                        .font(.title2.bold())
                        .multilineTextAlignment(.center)
                        .padding(.top, 14)
                        .accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("confirm.title")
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
                    if !request.item.lines.isEmpty {
                        Text(verbatim: request.item.lines.joined(separator: "\n"))
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                            .padding(.top, 8)
                    }
                    LastMinute(model: model)
                        .padding(.top, 8)
                }
                .padding(.horizontal, 28)
                .padding(.top, 28)
                .frame(maxWidth: .infinity)
            }
            .scrollBounceBehavior(.basedOnSize)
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

/// The time left, only in the last minute, in the danger colour; at zero an undecided request ends.
private struct LastMinute: View {
    let model: ConfirmSheetModel

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            let left = Int(model.remaining(at: context.date).rounded(.up))
            Group {
                if left <= 60 {
                    Text(L.Confirm.expiresIn(String(format: "%d:%02d", left / 60, left % 60)))
                        .font(.footnote.monospacedDigit())
                        .foregroundStyle(Color.dangerText)
                }
            }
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
