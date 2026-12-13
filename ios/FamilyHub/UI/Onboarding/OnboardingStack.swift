import HubKit
import SwiftUI

/// An onboarding's navigation stack: O1 at its root, or a link's flow over the tabs.
struct OnboardingStack: View {
    @Bindable var onboarding: Onboarding
    @Environment(AppModel.self) private var model

    var body: some View {
        NavigationStack(path: $onboarding.path) {
            Group {
                if let root = onboarding.root {
                    OnboardingStepView(step: root)
                } else {
                    WelcomeView(onboarding: onboarding)
                }
            }
            .toolbar {
                if onboarding.isOverTabs {
                    ToolbarItem(placement: .topBarLeading) {
                        Button(role: .close) { model.close(onboarding) }
                    }
                }
            }
            .navigationDestination(for: Onboarding.Step.self) { step in
                OnboardingStepView(step: step)
            }
        }
        .environment(onboarding)
    }
}

/// One step of an onboarding.
struct OnboardingStepView: View {
    let step: Onboarding.Step

    var body: some View {
        switch step {
        case .address(let flow): AddressView(flow: flow)
        case .paste(let hub, let kind): PasteLinkView(hub: hub, kind: kind)
        case .link(let flow): LinkFlowView(flow: flow)
        case .signIn(let flow): SignInView(flow: flow)
        }
    }
}

// MARK: O1

/// O1: the welcome screen.
struct WelcomeView: View {
    @Bindable var onboarding: Onboarding
    @Environment(AppModel.self) private var model
    @State private var pasteProblem: LocalizedStringResource?

    var body: some View {
        OnboardingPage {
            HaloIcon(size: 88)
            OnboardingHeading(title: Text(L.appName), text: Text(L.welcomeText))
            let known = model.env.knownHubs().filter { origin in !model.hubs.contains { $0.origin == origin } }
            if !known.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(L.welcomeFound)
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .textCase(.uppercase)
                        .accessibilityAddTraits(.isHeader)
                    ForEach(known, id: \.self) { origin in
                        Button { onboarding.signIn(to: origin) } label: {
                            HubRow(name: savedName(origin) ?? origin.host, origin: origin)
                        }
                        .buttonStyle(.plain)
                        .padding(12)
                        .glassEffect(.regular, in: .rect(cornerRadius: 16))
                    }
                }
                .padding(.top, 8)
            }
        } buttons: {
            if let pasteProblem {
                Text(pasteProblem)
                    .font(.footnote)
                    .foregroundStyle(Color.dangerText)
                    .multilineTextAlignment(.center)
            }
            PrimaryButton(title: L.scanTitle, symbol: "qrcode.viewfinder") { onboarding.showsScanner = true }
            AdaptiveButtons {
                PasteButton(payloadType: String.self) { strings in
                    Task { @MainActor in pasteProblem = model.paste(strings.first ?? "", expected: nil) }
                }
                .buttonBorderShape(.capsule)
                Button { onboarding.enterAddress() } label: { Text(L.welcomeSignIn) }
                    .buttonStyle(.glass)
            }
            // The real ways in come first; the demo is for anyone who has no hub (and App Review).
            if !onboarding.isOverTabs {
                Button { Task { await model.enterDemo() } } label: {
                    Label { Text(L.Demo.start) } icon: { Image(systemName: "play.circle") }
                        .font(.subheadline.weight(.semibold))
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
            }
            Text(L.welcomeFootnote)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        }
        .sheet(isPresented: $onboarding.showsScanner) {
            ScannerSheet()
        }
        .toolbar(onboarding.isOverTabs ? .visible : .hidden, for: .navigationBar)
    }

    private func savedName(_ origin: HubOrigin) -> String? {
        model.hubs.first { $0.origin == origin }?.name
    }
}

/// A hub as a row: the app's icon, its name, its address.
struct HubRow: View {
    let name: String
    let origin: HubOrigin
    var subtitle: Text?
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        AdaptiveHStack(spacing: 12) {
            Image("HubIcon")
                .resizable()
                .frame(width: 30 * tileScale.tileFactor, height: 30 * tileScale.tileFactor)
                .clipShape(.rect(cornerRadius: 7 * tileScale.tileFactor, style: .continuous))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: name)
                    .foregroundStyle(.primary)
                Text(verbatim: origin.string)
                    .font(.footnote.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                    .truncationMode(.middle)
                if let subtitle {
                    subtitle
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 0)
        }
        .contentShape(.rect)
    }
}

// MARK: O1a

/// O1a: the hub's address, typed. «Продолжить» opens O7 for it; a pasted `/join` link opens as O1's paste does. When a
/// `familyhub://open?hub=…&kind=connect` link prefilled it, the screen asks the person to confirm that address.
struct AddressView: View {
    @Bindable var flow: AddressFlow
    @FocusState private var focused: Bool

    var body: some View {
        OnboardingPage {
            HaloIcon(size: 72, symbol: "globe")
            if flow.asksToConfirmLink {
                OnboardingHeading(title: Text(L.addressLinkedTitle), text: Text(L.addressLinkedText))
            } else {
                OnboardingHeading(title: Text(L.addressTitle), text: Text(L.addressText))
            }
            TextField(text: $flow.text, prompt: Text(verbatim: "family.example.com")) { Text(L.addressField) }
                .font(flow.asksToConfirmLink ? .title3.monospaced().weight(.semibold) : .body)
                .keyboardType(.URL)
                .textContentType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .focused($focused)
                .onSubmit { flow.goOn() }
                .padding(14)
                .glassEffect(.regular, in: .rect(cornerRadius: 14))
            if let problem = flow.problem {
                Text(problem)
                    .font(.footnote)
                    .foregroundStyle(Color.dangerText)
                    .multilineTextAlignment(.center)
            }
        } buttons: {
            PrimaryButton(title: L.addressContinue) { flow.goOn() }
                .disabled(!flow.canGoOn)
        }
        .navigationBarTitleDisplayMode(.inline)
        // A link's address is shown to be read, not edited: no keyboard over it until the person taps the field.
        .onAppear { focused = !flow.asksToConfirmLink }
    }
}

// MARK: O2b

/// O2b: paste the link the person copied on a hub's page (after `familyhub://open?hub=…`). Only a link of that hub is
/// taken.
struct PasteLinkView: View {
    let hub: HubOrigin
    let kind: HubLink.Kind?
    @Environment(AppModel.self) private var model
    @State private var problem: LocalizedStringResource?

    var body: some View {
        OnboardingPage {
            HaloIcon(size: 72)
            OnboardingHeading(title: Text(title), text: Text(L.pasteText))
            HubAddressLine(origin: hub)
        } buttons: {
            if let problem {
                Text(problem)
                    .font(.footnote)
                    .foregroundStyle(Color.dangerText)
                    .multilineTextAlignment(.center)
            }
            PasteButton(payloadType: String.self) { strings in
                Task { @MainActor in problem = model.paste(strings.first ?? "", expected: hub) }
            }
            .buttonBorderShape(.capsule)
            .controlSize(.large)
        }
        .navigationBarTitleDisplayMode(.inline)
    }

    private var title: LocalizedStringResource {
        switch kind {
        case .invite: L.pasteTitleInvite
        case .device: L.pasteTitleDevice
        case .recovery: L.pasteTitleRecovery
        case .connect, nil: L.pasteTitle
        }
    }
}
