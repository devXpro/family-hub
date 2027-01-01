import HubKit
import SwiftUI

/// O1 when the app has no hub; otherwise the active hub (its tabs, its sign-in, or a state that stops it). Onboardings
/// over the tabs: a link's flow full screen, «Добавить хаб» in a sheet.
struct RootView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        @Bindable var model = model
        ZStack {
            if let root = model.rootOnboarding {
                OnboardingStack(onboarding: root)
                    .transition(.opacity)
            } else if let hub = model.active {
                ActiveHubView(hub: hub)
                    .id(hub.shell)
                    .transition(.opacity)
            }
        }
        .calmAnimation(.smooth(duration: 0.35), value: model.rootOnboarding == nil)
        .overlay { ToastOverlay() }
        // A tapped alert's link outside its hub: its host first, as a tab's links (PushCenter.openNotification).
        .alert(Text(L.Tabs.linkTitle), isPresented: Binding(get: { model.push.linking != nil },
                                                           set: { if !$0 { model.push.linking = nil } }),
               presenting: model.push.linking) { link in
            Button { model.push.open(link) } label: { Text(L.Tabs.linkOpen) }
            Button(role: .cancel) {} label: { Text(L.cancel) }
        } message: { link in
            Text(plain: L.Tabs.linkMessage(link.host))
        }
        // A confirmation's sheet, over whatever shows (ConfirmCenter): from a tapped push or the pending banner.
        .sheet(item: Binding(get: { model.push.confirms.sheet },
                             set: { if $0 == nil { model.push.confirms.close() } })) { sheet in
            ConfirmSheet(model: sheet) { model.push.confirms.close() }
        }
        .sheet(item: presented(sheet: true)) { onboarding in
            OnboardingStack(onboarding: onboarding)
                .environment(model)
        }
        .fullScreenCover(isPresented: $model.showsFarewell) {
            FarewellView()
                .environment(model)
        }
        .fullScreenCover(item: presented(sheet: false)) { onboarding in
            OnboardingStack(onboarding: onboarding)
                .environment(model)
                .overlay { ToastOverlay().environment(model) }
        }
        // The screen viewer of a module's live session (UI/Live, `openLive`): on its own hub only.
        .fullScreenCover(item: $model.live) { live in
            if let hub = model.active, hub.origin == live.target.origin {
                LiveViewer(model: live, hub: hub)
                    .environment(model)
                    // A confirmation tapped while the screen shows opens over it (the root cannot present now).
                    .sheet(item: Binding(get: { model.push.confirms.sheet },
                                         set: { if $0 == nil { model.push.confirms.close() } })) { sheet in
                        ConfirmSheet(model: sheet) { model.push.confirms.close() }
                    }
            }
        }
        // Another hub, or another person on it: the session was not theirs.
        .onChange(of: model.active?.shell) { model.live = nil }
        .onChange(of: model.linkEpoch) { model.live = nil }
    }

    /// The onboarding over the tabs: O1 («Добавить хаб») as a sheet, a link's flow full screen.
    private func presented(sheet: Bool) -> Binding<Onboarding?> {
        Binding(get: {
            guard let open = model.onboarding, (open.root == nil) == sheet else { return nil }
            return open
        }, set: { newValue in
            if newValue == nil, let open = model.onboarding, (open.root == nil) == sheet { model.onboarding = nil }
        })
    }
}

/// The active hub by its state.
struct ActiveHubView: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var model
    @State private var choosesHub = false
    /// The person signs in here: that page stays, its button spinning, until their tabs can be drawn.
    @State private var signsIn = false

    private var isSignedOut: Bool { if case .signedOut = hub.state { true } else { false } }

    var body: some View {
        Group {
            if isSignedOut || (signsIn && hub.isOpening) {
                ActiveSignInView(hub: hub)
            } else {
                page
            }
        }
        .onChange(of: isSignedOut, initial: true) { _, out in if out { signsIn = true } }
        .onChange(of: hub.isOpening) { _, opening in if !opening { signsIn = false } }
        .environment(hub)
        // The permission screen, once (PushCenter.hubReady).
        .sheet(isPresented: promptShown) {
            PushPermissionView()
                .environment(model)
        }
        .confirmationDialog(Text(L.otherHub), isPresented: $choosesHub, titleVisibility: .visible) {
            ForEach(model.hubs.filter { $0.origin != hub.origin }) { other in
                Button { Task { await model.activate(other) } } label: { Text(verbatim: "\(other.name) · \(other.origin.host)") }
            }
        }
    }

    @ViewBuilder private var page: some View {
        switch hub.state {
        case .starting, .connecting, .ready:
            // The launch's background, then the tabs with their first screen. Still bars only when this iPhone knows
            // nothing of the hub yet: with a snapshot the wait is short, and the snapshot is drawn at its end.
            Gate(isWhole: hub.state == .ready && !hub.isOpening, hasBars: hub.awaitsHub) { phase in
                switch phase {
                case .blank: Color(.systemGroupedBackground).ignoresSafeArea()
                case .bars: OpeningBars()
                case .whole: ShellView()
                }
            }
        case .unreachable(let error):
            problem(.offline(error))
        case .blocked(let verdict):
            problem(LinkProblem(verdict: verdict, origin: hub.origin), document: verdict.document)
        case .failed(let error):
            problem(.failed(error))
        case .signedOut:
            // `body` shows it.
            EmptyView()
        }
    }

    private var promptShown: Binding<Bool> {
        Binding(get: { model.push.prompt == hub.origin && hub.state == .ready },
                set: { if !$0, model.push.prompt == hub.origin { model.push.prompt = nil } })
    }

    private func problem(_ problem: LinkProblem, document: DiscoveryDocument? = nil) -> some View {
        let others = model.hubs.contains { $0.origin != hub.origin }
        return HubProblemView(problem: problem, origin: hub.origin, document: document,
                              retry: { await hub.connect(quiet: true) },
                              otherHub: others ? { choosesHub = true } : nil)
    }
}

/// The first screen of a hub nothing is known of yet, in the shape of the tabs: the large title, the rows and the tab bar
/// as still bars, where the real ones will be.
private struct OpeningBars: View {
    /// The system's: the navigation bar's line and the large title's under it, and how far the title sits in there.
    private static let bar: CGFloat = 54
    private static let largeTitle: CGFloat = 52

    var body: some View {
        NavigationStack {
            List { TabBars() }
                .listStyle(.insetGrouped)
                .scrollDisabled(true)
                .safeAreaInset(edge: .top, alignment: .leading, spacing: 0) {
                    SkeletonBar(width: 132, height: 22)
                        .padding(.horizontal, 20)
                        .frame(maxWidth: .infinity, minHeight: Self.largeTitle, alignment: .leading)
                        .padding(.top, Self.bar)
                }
                .toolbar(.hidden, for: .navigationBar)
                .overlay(alignment: .bottom) { tabs.ignoresSafeArea(edges: .bottom) }
        }
        .accessibilityIdentifier("opening.skeleton")
    }

    /// Nobody knows yet how many tabs there are: the bar has its place, and grey dots for its symbols.
    private var tabs: some View {
        HStack(spacing: 0) {
            ForEach(0..<4, id: \.self) { _ in
                Circle().fill(Color(.systemFill)).frame(width: 26, height: 26).frame(maxWidth: .infinity)
            }
        }
        .frame(height: 62)
        .background(Color(.secondarySystemGroupedBackground), in: .capsule)
        .padding(.horizontal, 21)
        .padding(.bottom, 21)
        .accessibilityHidden(true)
    }
}

/// O7 for the active hub (G5): its sign-in screen in place of the tabs.
struct ActiveSignInView: View {
    let hub: ActiveHub
    @Environment(AppModel.self) private var model
    @State private var made = Made()

    /// The flow, made once by the first frame that draws it.
    @MainActor
    private final class Made {
        private var flow: SignInFlow?

        func flow(_ hub: ActiveHub, _ model: AppModel) -> SignInFlow {
            if let flow { return flow }
            let fresh = SignInFlow(origin: hub.origin, hub: hub, model: model)
            flow = fresh
            return fresh
        }
    }

    var body: some View {
        let flow = made.flow(hub, model)
        NavigationStack { SignInView(flow: flow) }
            // Discovery when the hub's document came from the snapshot only (else the flow is ready at once).
            .onAppear { Task { await flow.start() } }
    }
}
