import HubKit
import SwiftUI

/// O3 → O4, O5, O6: the link is checked, then its steps run one screen at a time with dots and a back chevron. While it
/// is checked the page is there with what is known: the icon, the address, and what happens.
struct LinkFlowView: View {
    @Bindable var flow: LinkFlow
    @Environment(AppModel.self) private var model
    @Environment(Onboarding.self) private var onboarding
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Gate(isWhole: flow.phase != .checking) { phase in
            page(phase == .whole ? flow.phase : .checking)
        }
        .animation(reduceMotion ? .easeOut(duration: 0.2) : .smooth(duration: 0.35), value: flow.step)
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(flow.phase == .redeem && (flow.index > 0 || flow.step == .done))
    }

    private func page(_ phase: LinkFlow.Phase) -> some View {
        Group {
            switch phase {
            case .checking:
                hubPage(title: Text(L.appName), text: Text(L.checking), knowsHub: false)
            case .confirmHub:
                hubPage(title: flow.document.map { Text(verbatim: $0.name) } ?? Text(L.appName),
                        text: Text(L.confirmHubText), knowsHub: true)
            case .problem(let problem):
                HubProblemView(problem: problem, origin: flow.origin, document: flow.document,
                               retry: retryable(problem) ? { await flow.retry() } : nil,
                               close: { onboarding.drop(.link(flow)) })
            case .redeem:
                step
                    .id(flow.step)
                    .transition(slide)
            }
        }
        .toolbar {
            if phase == .redeem, flow.step != .done {
                ToolbarItem(placement: .principal) {
                    ProgressDots(current: flow.progress.current, total: flow.progress.total)
                }
                if flow.index > 0 {
                    ToolbarItem(placement: .topBarLeading) {
                        Button { flow.goBack() } label: { Image(systemName: "chevron.backward") }
                            .accessibilityLabel(Text(L.back))
                    }
                }
            }
        }
    }

    private var slide: AnyTransition {
        guard !reduceMotion else { return .opacity }
        return .asymmetric(insertion: .offset(x: flow.forward ? 24 : -24).combined(with: .opacity), removal: .opacity)
    }

    private func retryable(_ problem: LinkProblem) -> Bool {
        switch problem {
        case .offline, .rateLimited, .failed, .attestFailed, .verdict(.hubTooOld): true
        default: false
        }
    }

    @ViewBuilder private var step: some View {
        switch flow.step {
        case .welcome: welcome
        case .name: nameStep
        case .family: familyStep
        case .passkey: passkeyStep
        case .done: doneStep
        }
    }

    /// The address check of a hub that is not saved here: its name from discovery and its address, then «Продолжить»
    /// (its button spins behind the hub's page). The same page while the link is checked, with the buttons still waiting.
    private func hubPage(title: Text, text: Text, knowsHub: Bool) -> some View {
        OnboardingPage {
            HaloIcon(size: 72)
            OnboardingHeading(title: title, text: text)
            HubAddressLine(origin: flow.origin, prominent: true)
        } buttons: {
            PrimaryButton(title: L.confirmHubContinue, busy: flow.busy) { Task { await flow.confirmHub() } }
                .disabled(!knowsHub)
            Button { onboarding.drop(.link(flow)) } label: { Text(L.cancel) }
                .buttonStyle(.glass)
        }
    }

    // MARK: The steps

    @ViewBuilder private var welcome: some View {
        let family = flow.family
        OnboardingPage {
            switch flow.kind {
            case .recovery:
                HaloIcon(size: 72, symbol: "key.fill", tint: .orange)
                OnboardingHeading(title: Text(L.welcomeRecoveryTitle),
                                  text: Text(L.welcomeWho(flow.info?.name ?? "", family)))
                if let by = flow.info?.issuedBy {
                    Text(L.welcomeRecoveryBy(by)).font(.subheadline.weight(.semibold))
                }
                consequences
            case .device:
                HaloIcon(size: 88)
                OnboardingHeading(title: Text(L.welcomeDeviceTitle), text: Text(L.welcomeDeviceText))
                Text(L.welcomeWho(flow.info?.name ?? "", family))
                    .font(.subheadline.weight(.semibold))
                    .multilineTextAlignment(.center)
            case .owner where flow.info?.coOwner == true:
                HaloIcon(size: 88)
                OnboardingHeading(title: Text(L.welcomeCoOwnerTitle(family)), text: Text(L.welcomeCoOwnerText))
            case .owner:
                HaloIcon(size: 88)
                OnboardingHeading(title: Text(L.welcomeOwnerTitle(family)), text: Text(L.welcomeOwnerText))
            default:
                HaloIcon(size: 88)
                OnboardingHeading(title: Text(L.welcomeMemberTitle(family)), text: Text(L.welcomeMemberText))
            }
            HubAddressLine(origin: flow.origin)
        } buttons: {
            PrimaryButton(title: flow.kind == .recovery ? L.next : L.start) { flow.goOn() }
        }
    }

    private var consequences: some View {
        let name = flow.info?.name ?? ""
        return VStack(alignment: .leading, spacing: 10) {
            Text(L.recoveryConsequences).font(.headline)
            consequence("trash", L.recoveryWipe(name))
            consequence("person.crop.circle.badge.checkmark", L.recoveryKeep)
            consequence("list.bullet.rectangle", L.recoveryLog(name))
            consequence("exclamationmark.shield", L.recoveryNotYou(name))
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .glassEffect(.regular, in: .rect(cornerRadius: 20))
    }

    private func consequence(_ symbol: String, _ text: LocalizedStringResource) -> some View {
        Label { Text(text).font(.callout) } icon: { Image(systemName: symbol).foregroundStyle(.orange) }
    }

    private var nameStep: some View {
        OnboardingPage(types: true) {
            OnboardingHeading(title: Text(L.nameTitle), text: Text(L.nameText))
            TextField(text: $flow.name, prompt: Text(L.namePlaceholder)) { Text(L.nameLabel) }
                .textContentType(.givenName)
                .submitLabel(.next)
                .onSubmit { flow.goOn() }
                .padding(14)
                .glassEffect(.regular, in: .rect(cornerRadius: 14))
                .onChange(of: flow.name) { _, new in
                    if new.count > LinkFlow.nameLimit { flow.name = String(new.prefix(LinkFlow.nameLimit)) }
                }
            HubAddressLine(origin: flow.origin)
        } buttons: {
            PrimaryButton(title: L.next) { flow.goOn() }
                .disabled(!flow.canGoOn)
        }
    }

    private var familyStep: some View {
        OnboardingPage(types: true) {
            OnboardingHeading(title: Text(L.familyTitle), text: Text(L.familyText))
            TextField(text: $flow.familyName, prompt: Text(L.familyPlaceholder)) { Text(L.familyLabel) }
                .textContentType(.familyName)
                .submitLabel(.next)
                .onSubmit { flow.goOn() }
                .padding(14)
                .glassEffect(.regular, in: .rect(cornerRadius: 14))
                .onChange(of: flow.familyName) { _, new in
                    if new.count > LinkFlow.nameLimit { flow.familyName = String(new.prefix(LinkFlow.nameLimit)) }
                }
            // Its line is there before the first letter.
            Text(L.familyPreview(flow.trimmedFamily)).font(.footnote).foregroundStyle(.secondary)
                .opacity(flow.trimmedFamily.isEmpty ? 0 : 1)
                .accessibilityHidden(flow.trimmedFamily.isEmpty)
            HubAddressLine(origin: flow.origin)
        } buttons: {
            PrimaryButton(title: L.next) { flow.goOn() }
                .disabled(!flow.canGoOn)
        }
    }

    private var passkeyStep: some View {
        OnboardingPage(note: flow.note.map { OnboardingNote(text: noteText($0), isError: $0 != .cancelled) }) {
            HaloIcon(size: 72, symbol: model.env.biometry.symbol)
            OnboardingHeading(title: Text(passkeyTitle), text: Text(passkeyText))
            HubAddressLine(origin: flow.origin)
        } buttons: {
            PrimaryButton(title: L.passkeyButton, symbol: model.env.biometry.symbol, busy: flow.busy) {
                Task { await flow.createPasskey() }
            }
        }
    }

    private var passkeyTitle: LocalizedStringResource {
        switch model.env.biometry {
        case .faceID: L.passkeyTitleFaceID
        case .touchID: L.passkeyTitleTouchID
        case .none: L.passkeyTitlePasskey
        }
    }

    private var passkeyText: LocalizedStringResource {
        flow.kind == .recovery ? L.passkeyTextRecovery : L.passkeyTextApp
    }

    private func noteText(_ note: LinkFlow.PasskeyNote) -> LocalizedStringResource {
        switch note {
        case .cancelled: L.passkeyCancelled
        case .exists: L.passkeyExists
        case .failed: L.passkeyFailed
        case .error(let error): L.error(error.code)
        }
    }

    private var doneStep: some View {
        let family = flow.signedIn?.account.name ?? flow.family
        return OnboardingPage {
            HaloIcon(size: 72, symbol: "checkmark.circle.fill", tint: .green)
                .symbolEffect(.bounce, value: reduceMotion ? nil : flow.step)
            OnboardingHeading(title: Text(L.doneTitle(flow.signedIn?.person.name ?? flow.trimmedName)),
                              text: Text(doneText(family)))
            HubAddressLine(origin: flow.origin)
        } buttons: {
            PrimaryButton(title: L.doneButton) { Task { await flow.finish() } }
        }
        .sensoryFeedback(.success, trigger: flow.step)
    }

    private func doneText(_ family: String) -> LocalizedStringResource {
        switch flow.kind {
        case .device: L.doneDevice(family)
        case .recovery: L.doneRecovery(family)
        case .owner where flow.info?.coOwner == true: L.doneCoOwner(family)
        case .owner: L.doneOwner(family)
        default: L.doneMember(family)
        }
    }
}

/// Why a link or a hub cannot go on, full screen (O3's states, G3, G4, G4b, G4c).
struct HubProblemView: View {
    let problem: LinkProblem
    let origin: HubOrigin
    var document: DiscoveryDocument?
    /// Tries again; the full-screen "hub offline" also calls it by itself on the retry schedule (IA G3).
    var retry: (() async -> Void)?
    var close: (() -> Void)?
    /// «Другой хаб», when other hubs are saved.
    var otherHub: (() -> Void)?
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase
    @Environment(AppModel.self) private var model
    @State private var retrying = false
    /// The person tapped «Повторить»: it spins. The tries of the schedule show nothing.
    @State private var tapped = false
    /// Restarts the schedule; `retryAtOnce` makes its first try immediate (the network came back, the app returned).
    @State private var restarts = 0
    @State private var retryAtOnce = false

    private var isOffline: Bool {
        if case .offline = problem { true } else { false }
    }

    var body: some View {
        content
            .task(id: [restarts, isOffline ? 1 : 0]) {
                guard isOffline, retry != nil else { return }
                var attempt = 0
                var waits = !retryAtOnce
                retryAtOnce = false
                while !Task.isCancelled {
                    if waits {
                        try? await Task.sleep(for: RetrySchedule.delay(attempt: attempt))
                        attempt += 1
                    }
                    waits = true
                    if Task.isCancelled { return }
                    await tryAgain()
                }
            }
            .onChange(of: model.env.network.isOnline) { _, online in
                if online { restartAtOnce() }
            }
            .onChange(of: scenePhase) { _, phase in
                guard phase == .active else { return }
                if isOffline {
                    restartAtOnce()
                } else if case .verdict = problem {
                    // The operator may have updated the hub while the app was away (IA §8.2).
                    Task { await tryAgain() }
                }
            }
    }

    private func restartAtOnce() {
        guard isOffline else { return }
        retryAtOnce = true
        restarts += 1
    }

    private func tryAgain() async {
        guard let retry, !retrying else { return }
        retrying = true
        await retry()
        retrying = false
        tapped = false
    }

    private var content: some View {
        ContentUnavailableView {
            Label { Text(title) } icon: { Image(systemName: symbol).foregroundStyle(tint) }
        } description: {
            VStack(spacing: 8) {
                Text(plain: text)
                if showsAddress {
                    Text(verbatim: origin.string).font(.footnote.monospaced())
                }
            }
        } actions: {
            VStack(spacing: 12) {
                actionButton
                if retry != nil {
                    Button {
                        tapped = true
                        Task { await tryAgain() }
                    } label: {
                        Text(L.retry).spins(tapped).onAccent()
                    }
                    .accentFilledButton()
                    .disabled(tapped)
                }
                if let otherHub {
                    Button(action: otherHub) { Text(L.otherHub) }.buttonStyle(.glass)
                }
                if let close {
                    Button(action: close) { Text(L.close) }.buttonStyle(.glass)
                }
            }
        }
    }

    @ViewBuilder private var actionButton: some View {
        switch problem {
        case .verdict(.appTooOld(let doc)):
            if let store = doc.app?.appStoreURL.flatMap(URL.init(string:)) {
                Button { openURL(store) } label: { Text(L.appUpdate).onAccent() }.accentFilledButton()
            }
        case .verdict(.notAllowed):
            Button { openURL(origin.url) } label: { Text(L.openWeb).onAccent() }.accentFilledButton()
        default:
            EmptyView()
        }
    }

    /// The address under the text, unless the text names it.
    private var showsAddress: Bool {
        switch problem {
        case .notHub, .verdict(.hubTooOld): false
        default: true
        }
    }

    private var title: LocalizedStringResource {
        switch problem {
        case .notHub, .mismatch: L.notHubTitle
        case .offline(let error): error.code == .offline ? L.deviceOfflineTitle : L.offlineTitle
        case .verdict(.appTooOld): L.appTooOldTitle
        case .verdict(.notAllowed): L.notAllowedTitle
        case .verdict: L.hubTooOldTitle
        case .dead: L.invalidTitle
        case .rateLimited, .failed: L.errorTitle
        case .startAgain, .cannotAttest, .attestFailed: L.connectFailedTitle
        case .webOnly: L.setupTitle
        }
    }

    private var text: LocalizedStringResource {
        switch problem {
        case .notHub(let address): L.notHubText(address.string)
        case .mismatch: L.mismatch
        case .offline(let error): error.code == .offline ? L.error(.offline) : L.offlineText
        case .verdict(.appTooOld): L.appTooOldText
        case .verdict(.notAllowed): L.notAllowedText
        case .verdict: document.map { L.hubTooOldText(origin.string, $0.version) } ?? L.hubTooOldUnknown(origin.string)
        case .dead(.device): L.invalidDevice
        case .dead(.recovery): L.invalidRecovery
        case .dead: L.invalidJoin
        case .rateLimited: L.error(.rateLimited)
        case .webOnly: L.setupText
        case .failed(let error): L.error(error.code)
        case .startAgain: L.connectStartAgain
        case .cannotAttest: L.attestUnsupported
        case .attestFailed: L.attestFailed
        }
    }

    private var symbol: String {
        switch problem {
        case .offline(let error): error.code == .offline ? "wifi.slash" : "icloud.slash"
        case .dead: "link"
        case .verdict(.appTooOld): "arrow.down.app"
        case .verdict: "clock.badge.exclamationmark"
        case .webOnly: "safari"
        default: "exclamationmark.triangle"
        }
    }

    private var tint: Color {
        switch problem {
        case .dead, .rateLimited, .failed, .notHub, .mismatch, .startAgain, .cannotAttest, .attestFailed: .orange
        default: .secondary
        }
    }
}
