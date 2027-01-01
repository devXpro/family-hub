import HubKit
import SwiftUI

/// O7: sign in to a hub with the app's key (Face ID), or through the hub's own website when this iPhone has no key for
/// a hub that offers app connect. While discovery runs the page is there already: with a key here all of it is known
/// and the button waits; without one the words and the button that depend on the hub are still bars.
struct SignInView: View {
    let flow: SignInFlow
    @Environment(AppModel.self) private var model
    @State private var choosesHub = false

    var body: some View {
        Gate(isWhole: flow.phase != .checking) { phase in
            if phase == .whole, case .problem(let problem) = flow.phase {
                HubProblemView(problem: problem, origin: flow.origin, document: flow.document,
                               retry: { await flow.start(quiet: true) },
                               otherHub: otherHubs.isEmpty ? nil : { choosesHub = true })
            } else {
                // Asked again after a problem: the button waits again, there is no document to sign in with.
                page(flow.phase == .checking && phase == .whole ? .bars : phase)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(Text(L.otherHub), isPresented: $choosesHub, titleVisibility: .visible) {
            ForEach(otherHubs) { hub in
                Button { Task { await model.activate(hub) } } label: { Text(verbatim: "\(hub.name) · \(hub.origin.host)") }
            }
        }
    }

    private func page(_ phase: ScreenPhase) -> some View {
        let waits = phase != .whole
        // Whether the hub's own website signs in is known with discovery only.
        let unknown = waits && !flow.hasKey
        return OnboardingPage(note: waits || flow.footnote == .normal ? nil
                              : OnboardingNote(text: footnote, isError: footnoteIsError)) {
            HaloIcon(size: 72)
            OnboardingHeading(title: flow.title.map { Text(verbatim: $0) } ?? Text(L.appName),
                              text: Text(flow.usesSite || unknown ? L.siteText : subtitle))
                .opacity(unknown ? 0 : 1)
                .overlay { if unknown { heading(bars: phase == .bars) } }
            HubAddressLine(origin: flow.origin)
        } buttons: {
            // The note lies over the usual words, which keep their place.
            if !flow.usesSite, !unknown {
                Text(L.loginFootnote)
                    .font(.footnote)
                    .foregroundStyle(Color.secondary)
                    .multilineTextAlignment(.center)
                    .opacity(flow.footnote == .normal ? 1 : 0)
                    .accessibilityHidden(flow.footnote != .normal)
            }
            if unknown {
                PrimaryButton(title: L.loginButton) {}
                    .disabled(true)
                    .opacity(0)
                    .overlay { if phase == .bars { Capsule().fill(Color(.systemFill)) } }
                    .accessibilityHidden(true)
            } else if flow.usesSite {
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
                .disabled(waits || flow.footnote == .rateLimited)
            }
            if !otherHubs.isEmpty, flow.hub != nil {
                Button { choosesHub = true } label: { Text(L.otherHub) }
                    .buttonStyle(.glass)
            }
        }
    }

    /// The title, which is known, over the text's two lines as bars.
    private func heading(bars: Bool) -> some View {
        VStack(spacing: 10) {
            Text(L.appName).font(.title.bold())
            if bars {
                VStack(spacing: 10) {
                    SkeletonBar(width: 248)
                    SkeletonBar(width: 176)
                }
                .padding(.top, 6)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(L.checking))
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
