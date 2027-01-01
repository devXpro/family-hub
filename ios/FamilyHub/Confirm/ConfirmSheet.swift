import HubKit
import SwiftUI

/// The confirmation sheet (docs/PUSH.md, "Confirmations", step 2): the hub's name of the module and its id as the
/// sender (`ConfirmRequest.moduleLabel`), the module's title and lines as plain text (never a link), the code large, a
/// countdown; with a bundle its expected
/// values and its receiver (name, fingerprint, whether trusted and since when), or that the values will show here.
/// «Approve» and «Deny», nothing that approves several at once. Every text of the module is drawn verbatim. From a push
/// the request is still on its way: nothing for a moment, then still bars in its shape, then all of it.
struct ConfirmSheet: View {
    let model: ConfirmSheetModel
    let close: () -> Void
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        NavigationStack {
            Gate(isWhole: model.phase != .loading) { phase in
                ConfirmContent(model: model, screen: phase, close: close)
                    .navigationTitle(Text(L.Confirm.title))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        // While it loads, waits for a decision or sends it; an outcome or a problem has its own «Close».
                        if phase != .whole || isRequest {
                            ToolbarItem(placement: .cancellationAction) {
                                Button(role: .cancel) { close() } label: { Text(L.Confirm.close) }
                                    .disabled(model.phase == .working)
                                    .accessibilityIdentifier("confirm.close")
                            }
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

    /// The request itself is on screen, not the trust step or how it ended.
    private var isRequest: Bool {
        switch model.phase {
        case .loading, .ready: true
        case .working: !model.onTrustStep
        default: false
        }
    }
}

/// What a confirmation shows by its phase: the request, the trust step, the shown values, the outcome or a problem.
/// The confirmation sheet draws it, and so does a form's sheet that turned into a confirmation it cannot draw in its
/// compact look (`ConfirmInPlaceView`).
struct ConfirmContent: View {
    let model: ConfirmSheetModel
    /// How much of it there is to draw (the sheet of a push opens before the request is here).
    var screen = ScreenPhase.whole
    let close: () -> Void

    var body: some View {
        switch screen == .whole ? model.phase : .loading {
        case .working where model.onTrustStep, .trusting:
            if let request = model.request { TrustView(model: model, request: request) }
        case .loading, .ready, .working:
            RequestView(model: model, request: screen == .whole && model.phase != .loading ? model.request : nil,
                        bars: screen != .blank)
        case .showing(let until):
            ShownView(model: model, until: until)
        case .done(let outcome):
            OutcomeView(outcome: outcome, request: model.request, close: close)
        case .problem(let problem):
            ProblemView(problem: problem, retry: retry(problem), close: close)
        }
    }

    private func retry(_ problem: ConfirmSheetModel.Problem) -> (() async -> Void)? {
        switch problem {
        case .loadFailed: { await model.load() }
        case .notSent: { model.tryAgain() }
        default: nil
        }
    }
}

/// Step 2: the request and its decision, or still bars in its shape while it is on its way.
private struct RequestView: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest?
    let bars: Bool

    var body: some View {
        List {
            if let request {
                RequestRows(model: model, request: request)
            } else if bars {
                RequestBars()
            }
        }
        .listStyle(.insetGrouped)
        // The buttons sit in a bottom bar with the system's scroll edge under it: the last section («Получатель»)
        // scrolls fully clear of them and is never left half under a translucent strip.
        .safeAreaBar(edge: .bottom) {
            RequestButtons(model: model, request: request).opacity(request != nil || bars ? 1 : 0)
        }
    }
}

/// A request before it is here: the module's title card and the code card as still bars.
private struct RequestBars: View {
    var body: some View {
        Section {
            VStack(alignment: .leading, spacing: 12) {
                SkeletonBar(width: 124, height: 10)
                SkeletonBar(width: 232, height: 18)
                SkeletonBar(width: 176)
            }
            .padding(.vertical, 8)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(L.loading))
        Section {
            VStack(spacing: 14) {
                SkeletonBar(width: 44, height: 10)
                SkeletonBar(width: 148, height: 36)
                SkeletonBar(width: 220, height: 10)
                SkeletonBar(width: 92, height: 10)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 12)
        }
        .accessibilityHidden(true)
    }
}

/// The request's rows.
private struct RequestRows: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest

    var body: some View {
        Group {
            // A mint's facts lead, the bound site first, above the module's own title: what this iPhone saves is the
            // phone's word, the title only the module's.
            if let facts = model.mintFacts {
                MintSection(facts: facts, label: mintLabel)
            }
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
            // A pairing has no code card: the app checks the receiver's code itself, against one the person entered.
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
                            Label { Text(verbatim: fieldLabel(pair.key)) } icon: { Image(systemName: "checkmark.shield") }
                        }
                    }
                } header: {
                    Text(L.Confirm.checked)
                }
            }
            if let trust = request.trust {
                Section {
                    PairingRow(model: model, name: trust.name, module: request.moduleLabel)
                } header: {
                    Text(L.Confirm.pairHeader)
                } footer: {
                    Countdown(model: model)
                }
                // The trust step's protections: the loud warning, then the receivers already trusted for the module.
                if let warning = model.trustWarning {
                    Section {
                        TrustWarningBox(warning: warning, module: request.moduleLabel, pairing: true)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                    }
                }
                if !model.trusted.isEmpty {
                    Section {
                        TrustedList(pins: model.trusted, module: request.moduleLabel)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                    }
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
    }

    /// The label of a checked field as this iPhone last read the bundle's form, else its key.
    private func fieldLabel(_ key: String) -> String {
        guard let form = request.item.bundle?.form, let origin = HubOrigin(request.hub)?.string else { return key }
        return FormLabels.label(key, origin: origin, module: request.module, form: form) ?? key
    }

    /// The name of a mint's field: the label of the mint's form as this iPhone last read it, else «Website» for the
    /// bound site, else the key as a plain word.
    private func mintLabel(_ key: String, isWebsite: Bool) -> String {
        if let form = request.mint?.form, let origin = HubOrigin(request.hub)?.string,
           let label = FormLabels.label(key, origin: origin, module: request.module, form: form) {
            return label
        }
        return isWebsite ? String(localized: L.Confirm.mintWebsite) : MintFacts.plainKey(key)
    }
}

/// «Approve» and «Deny»: the pressed one spins while its answer is on its way, and the bar keeps its height. Before the
/// request is here both are still shapes without a word.
private struct RequestButtons: View {
    let model: ConfirmSheetModel
    let request: ConfirmRequest?
    @State private var denying = false

    /// A pairing under a warning: «Deny» comes first and «Approve» is not the filled default, as in the trust step.
    private var warns: Bool { request?.trust != nil && model.trustWarning != nil }
    private var working: Bool { model.phase == .working }

    var body: some View {
        VStack(spacing: 10) {
            if warns { deny }
            if model.canApprove {
                if warns || request == nil {
                    approve.buttonStyle(.bordered).controlSize(.large)
                } else {
                    approve.accentFilledButton()
                }
            }
            if !warns { deny }
        }
        .disabled(working || request == nil)
        .padding(.horizontal, 20)
        .padding(.vertical, 12)
    }

    private var approve: some View {
        Button {
            denying = false
            Task { await model.approve() }
        } label: {
            Label { Text(L.Confirm.approve) } icon: {
                Image(systemName: "faceid").busy(working && !denying)
            }
            .opacity(request == nil ? 0 : 1)
            .frame(maxWidth: .infinity)
        }
        .disabled(!model.isApprovable)
        .accessibilityHidden(request == nil)
        .accessibilityIdentifier("confirm.approve")
    }

    private var deny: some View {
        Button(role: .destructive) {
            denying = true
            Task { await model.deny() }
        } label: {
            Text(L.Confirm.deny)
                .busy(working && denying)
                .opacity(request == nil ? 0 : 1)
                .frame(maxWidth: .infinity)
        }
        .buttonStyle(.bordered)
        .controlSize(.large)
        .accessibilityHidden(request == nil)
        .accessibilityIdentifier("confirm.deny")
    }
}

private extension View {
    /// A spinner in this view's own place: what it is in does not change its size.
    func busy(_ on: Bool) -> some View {
        opacity(on ? 0 : 1).overlay { if on { ProgressView() } }
    }
}

/// A mint's "To save, sealed to this iPhone", the sheet's first section: the bound site first, then the other bound
/// texts and the given values in full (joiners written out), so a password a lying hub put among them would show in
/// clear, then each value this iPhone makes with its length. A field is named by its form's label this iPhone kept,
/// else by a plain word (`label`). The generated values themselves never show.
private struct MintSection: View {
    let facts: MintFacts
    let label: (_ key: String, _ isWebsite: Bool) -> String

    var body: some View {
        Section {
            ForEach(facts.given, id: \.key) { fact in
                LabeledContent {
                    Text(verbatim: fact.shown).font(.callout).multilineTextAlignment(.trailing)
                } label: {
                    Label { Text(verbatim: label(fact.key, fact.isWebsite)) } icon: {
                        Image(systemName: fact.isWebsite ? "globe" : "lock")
                    }
                }
                .accessibilityIdentifier("confirm.mint.given.\(fact.key)")
            }
            ForEach(facts.made, id: \.key) { made in
                LabeledContent {
                    Text(L.Confirm.mintMade(made.length)).font(.callout).multilineTextAlignment(.trailing)
                } label: {
                    Label { Text(verbatim: label(made.key, false)) } icon: { Image(systemName: "key") }
                }
                .accessibilityIdentifier("confirm.mint.made.\(made.key)")
            }
        } header: {
            Text(L.Confirm.mintHeader)
        }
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

/// A pairing's receiver: its name, what it will receive, then how its key compares with what the person entered on
/// this iPhone. With a code kept from a form: a check mark when it is that code, a warning when it is not (approving is
/// disabled, only «Deny» helps). With none kept: «Scan the Code» and a field to type it, and the check mark once what
/// was entered matches. There is never a code to compare by eye.
private struct PairingRow: View {
    let model: ConfirmSheetModel
    let name: String
    let module: String

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label { Text(verbatim: name).font(.headline) } icon: { Image(systemName: "desktopcomputer") }
            Text(L.Confirm.pairReceives(name, module: module))
                .font(.footnote)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("confirm.pair.receives")
            if model.codeOnSheet, model.trustCheck != nil {
                PairingCodeEntry(model: model, name: name)
            }
            switch model.trustCheck {
            case .matches:
                Label { Text(L.Confirm.pairMatch) } icon: { Image(systemName: "checkmark.circle.fill") }
                    .font(.callout.weight(.semibold))
                    .foregroundStyle(Color.successText)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("confirm.pair.match")
            case .mismatch where !model.codeOnSheet:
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
            case .mismatch:
                if model.isWrongEntry {
                    Label { Text(L.Confirm.pairWrong(name)) } icon: { Image(systemName: "exclamationmark.triangle.fill") }
                        .font(.callout.weight(.semibold))
                        .foregroundStyle(Color.dangerText)
                        .accessibilityElement(children: .combine)
                        .accessibilityIdentifier("confirm.pair.wrong")
                }
            case .needsCode:
                EmptyView()
            case nil:
                // A key that does not decode: refused at once, as a receiver's bad key.
                switch model.status {
                case .badKey: Text(L.Confirm.badKey).font(.footnote).foregroundStyle(Color.dangerText)
                default: EmptyView()
                }
            }
            if case .unknown = model.status {
                Text(L.Confirm.receiverUnknown).font(.footnote).foregroundStyle(Color.warningText)
            }
        }
        .padding(.vertical, 2)
    }
}

/// A pairing with no code kept on this iPhone: the person scans the receiver's QR code (the form fields' VisionKit
/// scanner; DEBUG `-fakeScan`) or types its code; «Approve» waits for a match.
private struct PairingCodeEntry: View {
    let model: ConfirmSheetModel
    let name: String
    @State private var scanning = false

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 10) {
            Text(L.Confirm.pairEnter(name)).font(.callout)
            if FieldScan.isOffered {
                Button {
                    if let fake = FieldScan.fakeText {
                        model.enteredCode = fake
                    } else {
                        scanning = true
                    }
                } label: {
                    Label { Text(L.Confirm.pairScan) } icon: { Image(systemName: "qrcode.viewfinder") }
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .controlSize(.large)
                .accessibilityIdentifier("confirm.pair.scan")
            }
            TextField(text: $model.enteredCode) { Text(L.Confirm.pairType) }
                .font(.body.monospaced())
                .textInputAutocapitalization(.characters)
                .autocorrectionDisabled()
                .textContentType(nil)
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
                .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(Color(.tertiarySystemFill)))
                .accessibilityIdentifier("confirm.pair.code")
        }
        .disabled(model.phase != .ready)
        .sheet(isPresented: $scanning) {
            FieldScanSheet { code in
                model.enteredCode = code
                scanning = false
            }
        }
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
    @State private var distrusting = false

    private var working: Bool { model.phase == .working }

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
        .disabled(working)
        .padding(.horizontal, 24)
        .padding(.vertical, 12)
        .background(.bar)
    }

    private var trust: some View {
        Button {
            distrusting = false
            Task { await model.trust() }
        } label: {
            Label { Text(L.Confirm.trust) } icon: { Image(systemName: "faceid").busy(working && !distrusting) }
                .frame(maxWidth: .infinity)
        }
        .accessibilityIdentifier("confirm.trust")
    }

    private var distrust: some View {
        Button(role: .destructive) {
            distrusting = true
            Task { await model.distrust() }
        } label: {
            Text(L.Confirm.distrust).busy(working && distrusting).frame(maxWidth: .infinity)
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
    /// On a pairing's sheet, whose button is «Deny».
    var pairing = false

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
            Text(pairing ? L.Confirm.pairRepair : L.Confirm.trustRepair).font(.callout)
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
    /// The screen is being recorded or mirrored: the values are covered while it is (SR1 P-L3), a capture already
    /// running when they appear included (SR2 L-2).
    @State private var captured = ScreenCapture.isCaptured

    var body: some View {
        shown
            .overlay {
                if captured {
                    ContentUnavailableView {
                        Label { Text(L.Forms.sealedCovered) } icon: { Image(systemName: "eye.slash") }
                    }
                    .background(Color(.systemGroupedBackground))
                    .accessibilityIdentifier("confirm.shown.covered")
                }
            }
            .onAppear { captured = captured || ScreenCapture.isCaptured }
            .onReceive(NotificationCenter.default.publisher(for: UIScreen.capturedDidChangeNotification)) { note in
                captured = (note.object as? UIScreen)?.isCaptured ?? false
            }
    }

    private var shown: some View {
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
        case .failed(.rules): L.Confirm.rules
        case .failed: L.Confirm.notOpened
        default: nil
        }
    }
}

/// Loading or answering failed, or the keys are gone.
private struct ProblemView: View {
    let problem: ConfirmSheetModel.Problem
    let retry: (() async -> Void)?
    let close: () -> Void
    @State private var retrying = false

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
                Button {
                    retrying = true
                    Task {
                        await retry()
                        retrying = false
                    }
                } label: {
                    Text(L.Confirm.retry).busy(retrying).frame(maxWidth: .infinity)
                }
                .accentFilledButton()
                .disabled(retrying)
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
