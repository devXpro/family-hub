import HubKit
import SwiftUI

/// O7: sign in to a hub with the app's key (Face ID), or through the hub's own website when this iPhone has no key for
/// a hub that offers app connect.
struct SignInView: View {
    let flow: SignInFlow
    @Environment(AppModel.self) private var model
    @State private var choosesHub = false

    var body: some View {
        Group {
            switch flow.phase {
            case .checking:
                VStack(spacing: 16) {
                    ProgressView().controlSize(.large)
                    HubAddressLine(origin: flow.origin)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            case .problem(let problem):
                HubProblemView(problem: problem, origin: flow.origin, document: flow.document,
                               retry: { await flow.start(quiet: true) },
                               otherHub: otherHubs.isEmpty ? nil : { choosesHub = true })
            case .ready:
                ready
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(Text(L.otherHub), isPresented: $choosesHub, titleVisibility: .visible) {
            ForEach(otherHubs) { hub in
                Button { Task { await model.activate(hub) } } label: { Text(verbatim: "\(hub.name) · \(hub.origin.host)") }
            }
        }
    }

    private var ready: some View {
        OnboardingPage {
            HaloIcon(size: 72)
            OnboardingHeading(title: flow.title.map { Text(verbatim: $0) } ?? Text(L.appName),
                              text: Text(flow.usesSite ? L.siteText : subtitle))
            HubAddressLine(origin: flow.origin)
        } buttons: {
            if !flow.usesSite || footnoteIsError {
                Text(footnote)
                    .font(.footnote)
                    .foregroundStyle(footnoteIsError ? Color.dangerText : Color.secondary)
                    .multilineTextAlignment(.center)
            }
            if flow.usesSite {
                PrimaryButton(title: flow.footnote == .attestFailed ? L.retry : L.siteButton,
                              symbol: flow.footnote == .attestFailed ? "arrow.clockwise" : "safari",
                              busy: flow.busy) {
                    Task {
                        if flow.footnote == .attestFailed {
                            await flow.retryAttestation()
                        } else {
                            await flow.connectThroughSite()
                        }
                    }
                }
                .disabled(flow.footnote == .rateLimited)
            } else {
                PrimaryButton(title: flow.busy ? L.loginWaiting : L.loginButton, symbol: model.env.biometry.symbol,
                              busy: flow.busy) {
                    Task { await flow.signIn() }
                }
                .disabled(flow.footnote == .rateLimited)
            }
            if !otherHubs.isEmpty, flow.hub != nil {
                Button { choosesHub = true } label: { Text(L.otherHub) }
                    .buttonStyle(.glass)
            }
        }
    }

    /// The other saved hubs, for «Другой хаб».
    private var otherHubs: [SavedHub] {
        model.hubs.filter { $0.origin != flow.origin }
    }

    private var subtitle: LocalizedStringResource {
        switch model.env.biometry {
        case .faceID: L.loginSubtitleFaceID
        case .touchID: L.loginSubtitleTouchID
        case .none: L.loginSubtitlePasskey
        }
    }

    private var footnote: LocalizedStringResource {
        switch flow.footnote {
        case .normal: L.loginFootnote
        case .cancelled: L.loginCancelled
        case .failed: L.loginFailed
        case .ended: L.loginEnded
        case .noKey: L.noKey
        case .startAgain: L.connectStartAgain
        case .cannotAttest: L.attestUnsupported
        case .attestFailed: L.attestFailed
        case .rateLimited: L.error(.rateLimited)
        case .error(let error): L.error(error.code)
        }
    }

    private var footnoteIsError: Bool {
        flow.footnote != .normal && flow.footnote != .cancelled
    }
}
