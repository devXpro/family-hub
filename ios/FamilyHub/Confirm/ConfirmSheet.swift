import HubKit
import SwiftUI

/// The confirmation sheet (docs/PUSH.md, "Confirmations", step 2): the hub's name of the module and its id as the
/// sender (`ConfirmRequest.moduleLabel`), the module's title and lines as plain text (never a link), the code large, a
/// countdown; with a bundle its expected
/// values and its receiver (name, fingerprint, whether trusted and since when), or that the values will show here.
/// «Approve» and «Deny», nothing that approves several at once. Every text of the module is drawn verbatim.
struct ConfirmSheet: View {
    let model: ConfirmSheetModel
    let close: () -> Void
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(Text(L.Confirm.title))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    // While it loads or waits for a decision; an outcome or a problem has its own «Close».
                    if model.phase == .loading || model.phase == .ready {
                        ToolbarItem(placement: .cancellationAction) {
                            Button(role: .cancel) { close() } label: { Text(L.Confirm.close) }
                                .accessibilityIdentifier("confirm.close")
                        }
                    }
                }
        }
        .interactiveDismissDisabled(model.phase == .working || model.phase == .trusting)
        // The values never stay up behind the app switcher or another app.
        .onChange(of: scenePhase) { _, phase in
            if phase != .active { model.hideShown() }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView().controlSize(.large).frame(maxWidth: .infinity, maxHeight: .infinity)
        case .ready, .working:
            if let request = model.request { RequestView(model: model, request: request) }
        case .trusting:
            if let request = model.request { TrustView(model: model, request: request) }
        case .showing(let until):
            ShownView(model: model, until: until)
        case .done(let outcome):
            OutcomeView(outcome: outcome, request: model.request, close: close)
        case .problem(let problem):
            ProblemView(problem: problem, retry: retry(problem), close: close)
        }
    }

    private func retry(_ problem: ConfirmSheetModel.Problem) -> (() -> Void)? {
        switch problem {
        case .loadFailed: { Task { await model.load() } }
        case .notSent: { model.tryAgain() }
        default: nil
        }
    }
}

/// Step 2: the request and its decision.
private struct RequestView: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest

    var body: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Confirm.from(request.moduleLabel))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Text(verbatim: request.item.title)
                        .font(.title2.weight(.semibold))
                        .accessibilityIdentifier("confirm.title")
                    ForEach(Array(request.item.lines.enumerated()), id: \.offset) { _, line in
                        Text(verbatim: line).font(.body)
                    }
                }
                .padding(.vertical, 4)
            }
            // A pairing has no code card: the app checks the code itself, and the fallback's fingerprint row is what
            // the person compares.
            if request.trust == nil {
                Section {
                    VStack(spacing: 6) {
                        Text(L.Confirm.code).font(.footnote).foregroundStyle(.secondary)
                        Text(verbatim: request.item.code)
                            .font(.system(size: 44, weight: .bold, design: .monospaced))
                            .tracking(6)
                            .accessibilityIdentifier("confirm.code")
                        Text(L.Confirm.codeHint).font(.footnote).foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        Countdown(model: model)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 6)
                }
            }
            if !request.expected.isEmpty {
                Section {
                    ForEach(request.expected, id: \.key) { pair in
                        LabeledContent {
                            Text(verbatim: pair.value).font(.callout).multilineTextAlignment(.trailing)
                        } label: {
                            Label { Text(verbatim: pair.key) } icon: { Image(systemName: "checkmark.shield") }
                        }
                    }
                } header: {
                    Text(L.Confirm.checked)
                }
            }
            if let trust = request.trust {
                Section {
                    PairingRow(name: trust.name, check: model.trustCheck, status: model.status)
                } header: {
                    Text(L.Confirm.pairHeader)
                } footer: {
                    Countdown(model: model)
                }
            } else if let receiver = request.receiver {
                Section {
                    ReceiverRow(name: receiver.name, status: model.status)
                } header: {
                    Text(L.Confirm.receiver)
                }
            } else if request.showSeconds != nil {
                Section { Text(L.Confirm.showInfo).font(.callout).foregroundStyle(.secondary) }
            }
            if let reason = model.denyOnly {
                Section {
                    Text(reason == .noKeys ? L.Confirm.noKeys : L.Confirm.otherDevice)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .listStyle(.insetGrouped)
        .safeAreaInset(edge: .bottom) { buttons }
    }

    private var buttons: some View {
        VStack(spacing: 10) {
            if model.phase == .working {
                ProgressView().controlSize(.large).padding(.vertical, 8)
            } else {
                if model.canApprove {
                    Button { Task { await model.approve() } } label: {
                        Label { Text(L.Confirm.approve) } icon: { Image(systemName: "faceid") }
                            .frame(maxWidth: .infinity)
                    }
                    .accentFilledButton()
                    .disabled(model.isMismatch)
                    .accessibilityIdentifier("confirm.approve")
                }
                Button(role: .destructive) { Task { await model.deny() } } label: {
                    Text(L.Confirm.deny).frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .controlSize(.large)
                .accessibilityIdentifier("confirm.deny")
            }
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 12)
        .background(.bar)
    }
}

/// The receiver: its name, fingerprint, and where it stands with this iPhone.
private struct ReceiverRow: View {
    let name: String
    let status: ReceiverStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label { Text(verbatim: name).font(.headline) } icon: { Image(systemName: "desktopcomputer") }
            if let fingerprint {
                LabeledContent {
                    Text(verbatim: fingerprint).font(.callout.monospaced())
                } label: {
                    Text(L.Confirm.fingerprint).font(.footnote).foregroundStyle(.secondary)
                }
            }
            standing.font(.footnote)
        }
        .accessibilityElement(children: .combine)
    }

    private var fingerprint: String? {
        switch status {
        case .new(let f), .pinned(let f, _): f
        case .changed(_, let offered): offered
        default: nil
        }
    }

    @ViewBuilder private var standing: some View {
        switch status {
        case .new:
            Text(L.Confirm.receiverNew).foregroundStyle(Color.warningText)
        case .pinned(_, let since):
            Text(L.Confirm.receiverPinned(since.formatted(date: .abbreviated, time: .omitted)))
                .foregroundStyle(Color.successText)
        case .changed:
            Text(L.Confirm.changedTitle).foregroundStyle(Color.dangerText)
        case .badKey:
            Text(L.Confirm.badKey).foregroundStyle(Color.dangerText)
        case .unknown:
            Text(L.Confirm.receiverUnknown).foregroundStyle(Color.warningText)
        case .none:
            EmptyView()
        }
    }
}

/// A pairing's receiver: its name, then how its key compares with what the person entered on this iPhone: a check
/// mark when it is that code, a warning when it is not (approving is disabled), else the code to compare by eye.
private struct PairingRow: View {
    let name: String
    let check: TrustCheck?
    let status: ReceiverStatus

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label { Text(verbatim: name).font(.headline) } icon: { Image(systemName: "desktopcomputer") }
            switch check {
            case .matches:
                Label { Text(L.Confirm.pairMatch) } icon: { Image(systemName: "checkmark.circle.fill") }
                    .font(.callout.weight(.semibold))
                    .foregroundStyle(Color.successText)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("confirm.pair.match")
            case .mismatch:
                VStack(alignment: .leading, spacing: 4) {
                    Label { Text(L.Confirm.pairMismatchTitle) } icon: {
                        Image(systemName: "exclamationmark.triangle.fill")
                    }
                    .font(.callout.weight(.semibold))
                    Text(L.Confirm.pairMismatchText).font(.callout)
                }
                .foregroundStyle(Color.dangerText)
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("confirm.pair.mismatch")
            case .compare(let fingerprint):
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: fingerprint)
                        .font(.title3.monospaced().weight(.semibold))
                        .accessibilityIdentifier("confirm.pair.fingerprint")
                    Text(L.Confirm.pairCompare(name)).font(.callout).foregroundStyle(.secondary)
                }
            case nil:
                // A key that does not decode: refused at once, as a receiver's bad key.
                if case .badKey = status { Text(L.Confirm.badKey).font(.footnote).foregroundStyle(Color.dangerText) }
            }
        }
        .padding(.vertical, 2)
    }
}

/// The time left; at zero an undecided request ends.
private struct Countdown: View {
    let model: ConfirmSheetModel

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            let left = Int(model.remaining(at: context.date).rounded(.up))
            Text(L.Confirm.expiresIn(String(format: "%d:%02d", left / 60, left % 60)))
                .font(.footnote.monospacedDigit())
                .foregroundStyle(left <= 15 ? Color.dangerText : .secondary)
                .onChange(of: left) { _, now in if now == 0 { model.tick() } }
        }
    }
}

/// The trust step for a receiver this iPhone has not seen: compare the fingerprint, then trust (and approve, one Face
/// ID) or not (denied). When the module already has trusted receivers they are listed, and the step warns: loudest
/// when one of them has the same name, and then no button is the filled default.
private struct TrustView: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest

    var body: some View {
        let warning = model.trustWarning
        ScrollView {
            VStack(spacing: 18) {
                Image(systemName: warning == nil ? "person.badge.shield.checkmark" : "exclamationmark.triangle.fill")
                    .font(.system(size: 52))
                    .foregroundStyle(warning == nil ? Color.accentColor : Color.dangerText)
                Text(L.Confirm.trustTitle(request.receiver?.name ?? ""))
                    .font(.title2.weight(.semibold))
                    .multilineTextAlignment(.center)
                if case .new(let fingerprint) = model.status {
                    VStack(spacing: 4) {
                        Text(L.Confirm.fingerprint).font(.footnote).foregroundStyle(.secondary)
                        Text(verbatim: fingerprint)
                            .font(.title3.monospaced().weight(.semibold))
                            .accessibilityIdentifier("confirm.trust.fingerprint")
                    }
                }
                if let warning { TrustWarningBox(warning: warning, module: request.moduleLabel) }
                Text(L.Confirm.trustText)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                if !model.trusted.isEmpty { TrustedList(pins: model.trusted, module: request.moduleLabel) }
            }
            .padding(24)
            .frame(maxWidth: .infinity)
        }
        .safeAreaInset(edge: .bottom) { buttons(warning: warning != nil) }
    }

    /// With a warning, «Don't Trust» comes first and neither button is the filled default.
    private func buttons(warning: Bool) -> some View {
        VStack(spacing: 10) {
            if warning { distrust }
            if warning {
                trust.buttonStyle(.bordered).controlSize(.large)
            } else {
                trust.accentFilledButton()
            }
            if !warning { distrust }
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 12)
        .background(.bar)
    }

    private var trust: some View {
        Button { Task { await model.trust() } } label: {
            Label { Text(L.Confirm.trust) } icon: { Image(systemName: "faceid") }.frame(maxWidth: .infinity)
        }
        .accessibilityIdentifier("confirm.trust")
    }

    private var distrust: some View {
        Button(role: .destructive) { Task { await model.distrust() } } label: {
            Text(L.Confirm.distrust).frame(maxWidth: .infinity)
        }
        .buttonStyle(.bordered)
        .controlSize(.large)
        .accessibilityIdentifier("confirm.distrust")
    }
}

/// The trust step's warning: a trusted receiver of the module has the same name, or the module already has one; and
/// what a receiver set up again looks like.
private struct TrustWarningBox: View {
    let warning: ConfirmSheetModel.TrustWarning
    let module: String

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label {
                Text(title).font(.headline)
            } icon: {
                Image(systemName: "exclamationmark.triangle.fill")
            }
            .foregroundStyle(Color.dangerText)
            if case .sameName(let pin) = warning {
                Text(L.Confirm.trustSameNameText(module: module, name: pin.name,
                                                 date: pin.pinnedAt.formatted(date: .abbreviated, time: .omitted),
                                                 fingerprint: pin.fingerprint))
                    .font(.callout)
            }
            Text(L.Confirm.trustRepair).font(.callout)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(RoundedRectangle(cornerRadius: 14).fill(Color.red.opacity(0.12)))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier(warningID)
    }

    private var title: LocalizedStringResource {
        switch warning {
        case .sameName: L.Confirm.trustSameNameTitle
        case .another: L.Confirm.trustAnotherTitle(module)
        }
    }

    private var warningID: String {
        switch warning {
        case .sameName: "confirm.trust.warning.samename"
        case .another: "confirm.trust.warning.another"
        }
    }
}

/// The receivers this iPhone already trusts for the module: name, fingerprint, since when.
private struct TrustedList: View {
    let pins: [ReceiverPin]
    let module: String

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L.Confirm.trustTrusted(module)).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
            ForEach(pins) { pin in
                VStack(alignment: .leading, spacing: 2) {
                    Label { Text(verbatim: pin.name).font(.subheadline.weight(.semibold)) } icon: {
                        Image(systemName: "desktopcomputer")
                    }
                    Text(verbatim: pin.fingerprint).font(.footnote.monospaced())
                    Text(L.Confirm.since(pin.pinnedAt.formatted(date: .abbreviated, time: .omitted)))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(RoundedRectangle(cornerRadius: 14).fill(Color(.secondarySystemBackground)))
        .accessibilityIdentifier("confirm.trust.trusted")
    }
}

/// The opened values of `show`, for a few seconds, then gone.
private struct ShownView: View {
    let model: ConfirmSheetModel
    let until: Date

    var body: some View {
        List {
            Section {
                ForEach(model.shown) { item in
                    LabeledContent {
                        Text(verbatim: item.value)
                            .font(.body.monospaced())
                            .textSelection(.disabled)
                            .privacySensitive()
                    } label: {
                        Text(verbatim: item.key)
                    }
                    .accessibilityIdentifier("confirm.shown.\(item.key)")
                }
            } header: {
                Text(L.Confirm.showTitle)
            } footer: {
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    let left = max(0, Int(until.timeIntervalSince(context.date).rounded(.up)))
                    Text(verbatim: String(format: "0:%02d", left)).monospacedDigit()
                }
            }
        }
        .safeAreaInset(edge: .bottom) {
            Button { model.hideShown() } label: { Text(L.Confirm.hide).frame(maxWidth: .infinity) }
                .accentFilledButton()
                .padding(20)
                .accessibilityIdentifier("confirm.hide")
        }
    }
}

/// How it ended.
private struct OutcomeView: View {
    let outcome: ConfirmSheetModel.Outcome
    let request: ConfirmRequest?
    let close: () -> Void

    var body: some View {
        VStack(spacing: 16) {
            Spacer(minLength: 0)
            Image(systemName: symbol.name)
                .font(.system(size: 56))
                .foregroundStyle(symbol.color)
            if let title { Text(title).font(.title2.weight(.semibold)).multilineTextAlignment(.center) }
            if let text {
                Text(text).font(.callout).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Spacer(minLength: 0)
            Button { close() } label: { Text(L.Confirm.close).frame(maxWidth: .infinity) }
                .accentFilledButton()
                .accessibilityIdentifier("confirm.done")
        }
        .padding(24)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("confirm.outcome")
    }

    private var symbol: (name: String, color: Color) {
        switch outcome {
        case .approved, .sent, .paired, .shown: ("checkmark.circle.fill", .green)
        case .denied: ("xmark.circle.fill", .secondary)
        case .failed(.receiverChanged), .forged: ("exclamationmark.triangle.fill", .red)
        case .failed: ("exclamationmark.circle.fill", .orange)
        case .decided, .settled: ("info.circle.fill", .secondary)
        case .expired: ("clock.badge.xmark", .secondary)
        }
    }

    private var title: LocalizedStringResource? {
        switch outcome {
        case .approved, .sent, .paired, .shown: L.Confirm.approved
        case .denied: L.Confirm.denied
        case .failed(.receiverChanged): L.Confirm.changedTitle
        case .forged: L.Confirm.forgedTitle
        case .failed: nil
        case .decided(let state): state == "approved" ? L.Confirm.decidedApproved
            : state == "denied" ? L.Confirm.decidedDenied : L.Confirm.settled
        case .settled: L.Confirm.settled
        case .expired: L.Confirm.expired
        }
    }

    private var text: LocalizedStringResource? {
        switch outcome {
        case .sent(let name): L.Confirm.sent(name)
        case .paired(let name): L.Confirm.paired(name)
        case .failed(.receiverChanged): L.Confirm.changedText(request?.receiverName ?? "")
        case .forged: L.Confirm.forgedText
        case .failed(.receiverKey): L.Confirm.badKey
        case .failed(.mismatch): L.Confirm.mismatch
        case .failed(.tooLarge): L.Confirm.tooLarge
        case .failed: L.Confirm.notOpened
        default: nil
        }
    }
}

/// Loading or answering failed, or the keys are gone.
private struct ProblemView: View {
    let problem: ConfirmSheetModel.Problem
    let retry: (() -> Void)?
    let close: () -> Void

    var body: some View {
        VStack(spacing: 16) {
            Spacer(minLength: 0)
            Image(systemName: symbol)
                .font(.system(size: 52))
                .foregroundStyle(.orange)
            Text(text).font(.callout).multilineTextAlignment(.center)
                .accessibilityIdentifier("confirm.problem")
            Spacer(minLength: 0)
            if let retry {
                Button { retry() } label: { Text(L.Confirm.retry).frame(maxWidth: .infinity) }
                    .accentFilledButton()
                    .accessibilityIdentifier("confirm.retry")
            }
            Button { close() } label: { Text(L.Confirm.close).frame(maxWidth: .infinity) }
                .buttonStyle(.bordered)
                .controlSize(.large)
        }
        .padding(24)
    }

    private var symbol: String {
        switch problem {
        case .keysGone: "faceid"
        case .notSent: "exclamationmark.lock"
        default: "wifi.exclamationmark"
        }
    }

    private var text: LocalizedStringResource {
        switch problem {
        case .loadFailed: L.Confirm.loadFailed
        case .sendFailed: L.Confirm.sendFailed
        case .keysGone: L.Confirm.keysGone
        case .notSent: L.Confirm.notSent
        }
    }
}
