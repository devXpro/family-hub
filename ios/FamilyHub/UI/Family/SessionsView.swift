import HubKit
import Observation
import SwiftUI

/// F8's logic: the person's own sessions (browsers and apps), signing one out, signing out every other.
@Observable
@MainActor
final class SessionsModel {
    let hub: ActiveHub
    private(set) var sessions: [SessionInfo]?
    private(set) var loadError: (any Error)?

    /// Starts from the hub's snapshot, read again by `load`.
    init(hub: ActiveHub) {
        self.hub = hub
        sessions = hub.snapshot?.sessions
    }

    func load() async {
        do {
            let fresh = try await hub.call { try await $0.sessions() }
            if fresh != sessions { sessions = fresh }
            loadError = nil
            hub.keep { $0.sessions = fresh }
        } catch is CancellationError {
        } catch {
            if sessions == nil { loadError = error }
        }
    }

    /// There is a session besides this one to sign out.
    var hasOthers: Bool { sessions?.contains { !$0.current } ?? false }

    /// Signs out another session (always a step-up). `404`: it ended meanwhile, so the list is read again.
    func signOut(_ session: SessionInfo) async throws {
        do {
            try await hub.call(stepUp: L.Family.stepUpSessionRevoke) { try await $0.deleteSession(id: session.id) }
            sessions?.removeAll { $0.id == session.id }
            let left = sessions
            hub.keep { $0.sessions = left }
        } catch let error as HubError where error.code == .notFound {
            await load()
            throw error
        }
    }

    /// «Выйти на других устройствах»: the hub ends every other session and answers this one's new token, which HubKit
    /// stores; the list is read again.
    func signOutOthers() async throws {
        try await hub.call(stepUp: L.Family.stepUpSessionsRevoke) { try await $0.revokeOtherSessions() }
        await load()
    }

    // MARK: The row's words

    /// «Family Hub AI на iPhone», «Chrome на Mac»; without a client «Приложение на iPhone» / «Браузер на Mac». The hub's
    /// English `label` is never shown.
    static func title(_ session: SessionInfo) -> String {
        let client = session.client.flatMap { $0.isEmpty ? nil : $0 }
            ?? String(localized: session.kind == .app ? L.Family.sessionKindApp : L.Family.sessionKindBrowser)
        guard let platform = session.platform, !platform.isEmpty else { return client }
        return String(localized: L.Family.sessionLabel(client, platform))
    }

    static func symbol(_ session: SessionInfo) -> String {
        switch session.platform {
        case "iPhone", "Android": "iphone"
        case "iPad": "ipad"
        case "Mac", "Windows", "Linux", "ChromeOS": "laptopcomputer"
        default: session.kind == .app ? "iphone" : "globe"
        }
    }
}

/// F8 «Где выполнен вход»: this device first, then the others by recent use, each with «Выйти».
struct SessionsView: View {
    let hub: ActiveHub
    let onChange: () -> Void
    @Environment(AppModel.self) private var appModel
    @State private var model: SessionsModel
    @State private var ending: SessionInfo?
    @State private var confirmsOthers = false
    @State private var busy = false
    @State private var error: (any Error)?

    init(hub: ActiveHub, onChange: @escaping () -> Void) {
        self.hub = hub
        self.onChange = onChange
        _model = State(initialValue: SessionsModel(hub: hub))
    }

    var body: some View {
        List {
            if let sessions = model.sessions {
                Section {
                    ForEach(sessions) { session in
                        row(session)
                    }
                } footer: {
                    Text(L.Family.sessionsFooter)
                }
                if model.hasOthers {
                    Section {
                        Button(role: .destructive) { confirmsOthers = true } label: {
                            HStack {
                                Spacer()
                                if busy { ProgressView() } else { Text(L.Family.sessionsRevoke) }
                                Spacer()
                            }
                        }
                        .disabled(busy)
                    } footer: {
                        Text(L.Family.sessionsRevokeFooter)
                    }
                }
            } else if let error = model.loadError {
                Section { CompactError(error: error) { Task { await model.load() } } }
            } else {
                Section { PlaceholderRows(count: 2) }
            }
        }
        .navigationTitle(Text(L.Family.sessions))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .onHubRefresh { await model.load() }
        .task {
            await model.load()
            if FamilyDebug.has("session-signout") { ending = model.sessions?.first { !$0.current } }
        }
        .confirmationDialog(Text(L.Family.sessionSignOutConfirm(ending.map(SessionsModel.title) ?? "")),
                            isPresented: endingShown, titleVisibility: .visible, presenting: ending) { session in
            Button(role: .destructive) { Task { await signOut(session) } } label: { Text(L.Family.sessionSignOut) }
        } message: { _ in
            Text(L.Family.sessionSignOutText)
        }
        .confirmationDialog(Text(L.Family.sessionsConfirm), isPresented: $confirmsOthers, titleVisibility: .visible) {
            Button(role: .destructive) { Task { await signOutOthers() } } label: { Text(L.Family.sessionsConfirmAction) }
        } message: {
            Text(L.Family.sessionsConfirmText)
        }
        .errorAlert($error)
    }

    private var endingShown: Binding<Bool> {
        Binding(get: { ending != nil }, set: { if !$0 { ending = nil } })
    }

    /// «Это устройство · с 7 дек.»: the first words in the accent colour, the rest secondary, one wrapping text.
    private static func thisDeviceLine(_ since: String) -> AttributedString {
        var this = AttributedString(String(localized: L.Family.sessionThis))
        this.foregroundColor = Color.accentColor
        this.inlinePresentationIntent = .stronglyEmphasized
        var rest = AttributedString(" · \(since)")
        rest.foregroundColor = Color.secondary
        return this + rest
    }

    private func row(_ session: SessionInfo) -> some View {
        let title = SessionsModel.title(session)
        let since = String(localized: L.Family.sessionSince(AppFormat.day(session.createdAt)))
        return AdaptiveHStack(spacing: 12) {
            IconTile(symbol: SessionsModel.symbol(session), color: Color(tile: session.kind == .app ? .blue : .gray))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: title)
                if session.current {
                    Text(Self.thisDeviceLine(since))
                        .font(.footnote)
                } else {
                    Text(verbatim: AppFormat.join([
                        String(localized: L.Family.sessionSeen(AppFormat.relative(session.lastSeenAt))), since,
                    ]))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 8)
            // This device's session is the app's own: «Выйти» in F1 ends it.
            if !session.current {
                Button { ending = session } label: {
                    Text(L.Family.sessionSignOut)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(Color.dangerText)
                        .padding(.horizontal, 12)
                        .frame(minHeight: 32)
                        .background(Color(.tertiarySystemFill), in: .capsule)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(L.Family.sessionSignOutLabel(title)))
            }
        }
    }

    private func signOut(_ session: SessionInfo) async {
        let title = SessionsModel.title(session)
        do {
            try await model.signOut(session)
            appModel.showToast(L.Family.sessionSignOutDone(title), haptic: .warning)
            onChange()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            // ended meanwhile: the list was read again
        } catch {
            self.error = error
        }
    }

    private func signOutOthers() async {
        busy = true
        defer { busy = false }
        do {
            try await model.signOutOthers()
            appModel.showToast(L.Family.sessionsDone, haptic: .warning)
            onChange()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
