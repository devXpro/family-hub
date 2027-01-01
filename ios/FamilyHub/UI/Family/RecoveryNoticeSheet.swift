import HubKit
import SwiftUI

/// One of the person's own assistant connections, as the access-restored notice lists it.
struct NoticeConnection: Identifiable, Hashable, Sendable {
    /// The id `DELETE /api/account/connections/{id}` takes.
    let id: String
    /// "chatgpt", "claude", ...
    let assistant: String
    /// ChatGPT, Claude, or the client's own name.
    let assistantName: String
    /// The service it is connected to.
    let service: String
    let since: Date?

    init(id: String, assistant: String, assistantName: String, service: String, since: Date?) {
        self.id = id
        self.assistant = assistant
        self.assistantName = assistantName
        self.service = service
        self.since = since
    }

    /// From a connection of the account and the family's services (for the service's name).
    init(_ connection: Connection, modules: [AccountModule]) {
        let service = connection.resource.isBundle
            ? BundleCard.fallbackName
            : modules.first { $0.id == connection.resource.id }?.name ?? connection.resource.name ?? ""
        let name: String
        switch connection.assistant {
        case "chatgpt": name = "ChatGPT"
        case "claude": name = "Claude"
        default: name = connection.clientName
        }
        self.init(id: connection.id, assistant: connection.assistant, assistantName: name, service: service,
                  since: connection.createdAt)
    }
}

extension ActiveHub {
    /// The signed-in person's own assistant connections (an owner reads the family's, so these are filtered).
    func ownConnections() async -> [NoticeConnection] {
        await data.refresh(.connections)
        guard let id = me?.person.id, let connections = data[.connections] else { return [] }
        let modules = data[.account]?.modules ?? []
        return connections.filter { $0.person.id == id }.map { NoticeConnection($0, modules: modules) }
    }

    /// «Отключить все»: every connection one by one, each tried even if another is refused; one step-up (asked by the
    /// first) covers the rest. A connection that is gone already counts as done.
    func disconnectAll(_ ids: [String]) async throws {
        try await call(stepUp: L.Family.stepUpDisconnectAll) { api in
            var failure: (any Error)?
            for id in ids {
                do {
                    try await api.revokeConnection(id: id)
                } catch let error as HubError where error.code == .stepUpRequired {
                    throw error
                } catch let error as HubError where error.code == .notFound {
                } catch {
                    failure = failure ?? error
                }
            }
            if let failure { throw failure }
        }
        await data.refresh(.services, maxAge: .zero)
    }
}

/// O10's notice for a person whose connections survived the recovery: the words, the connections and «Отключить все».
/// Shown by the presenter over whatever is on screen; `onClose` is the «Понятно» button.
struct RecoveryNoticeSheet: View {
    let title: String
    let message: String
    let button: String
    let connections: [NoticeConnection]
    let disconnectAll: @MainActor () async throws -> Void
    let onClose: () -> Void

    @State private var remaining: [NoticeConnection]
    @State private var confirms = false
    @State private var busy = false
    @State private var disconnected = false
    @State private var error: (any Error)?

    init(title: String, message: String, button: String, connections: [NoticeConnection],
         disconnectAll: @escaping @MainActor () async throws -> Void, onClose: @escaping () -> Void) {
        self.title = title
        self.message = message
        self.button = button
        self.connections = connections
        self.disconnectAll = disconnectAll
        self.onClose = onClose
        _remaining = State(initialValue: connections)
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 12) {
                Image(systemName: "key.fill")
                    .font(.system(size: 40))
                    .foregroundStyle(.orange)
                    .padding(.top, 8)
                    .accessibilityHidden(true)
                Text(verbatim: title).font(.title3.bold()).accessibilityAddTraits(.isHeader)
                Text(verbatim: message).font(.subheadline).foregroundStyle(.secondary)
                connectionsBlock
            }
            .multilineTextAlignment(.center)
            .padding(24)
        }
        .pinnedBottomBar {
            Button(action: onClose) {
                Text(verbatim: button).font(.headline).frame(maxWidth: .infinity, minHeight: 30).onAccent()
            }
            .accentFilledButton()
            .controlSize(.large)
            .padding(.horizontal, 24)
            .padding(.bottom, 8)
        }
        .confirmationDialog(Text(L.Family.noticeDisconnectAllConfirm), isPresented: $confirms, titleVisibility: .visible) {
            Button(role: .destructive) { Task { await run() } } label: { Text(L.Family.noticeDisconnectAll) }
        } message: {
            Text(L.Family.noticeDisconnectAllText)
        }
        .errorAlert($error)
    }

    @ViewBuilder
    private var connectionsBlock: some View {
        if disconnected {
            Label { Text(L.Family.noticeDisconnected) } icon: { Image(systemName: "checkmark.circle.fill").foregroundStyle(.green) }
                .font(.subheadline)
                .padding(.top, 8)
        } else if !remaining.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text(L.Family.noticeConnections).font(.footnote).foregroundStyle(.secondary)
                VStack(spacing: 10) {
                    ForEach(remaining) { connection in
                        HStack(spacing: 12) {
                            assistantTile(connection.assistant)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: connection.assistantName).font(.subheadline)
                                Text(verbatim: AppFormat.join([
                                    connection.service,
                                    connection.since.map { String(localized: L.Family.connectedOn(AppFormat.day($0))) },
                                ]))
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            }
                            Spacer(minLength: 0)
                        }
                    }
                }
                .padding(12)
                .background(Color(.secondarySystemFill), in: .rect(cornerRadius: 14, style: .continuous))
                Text(L.Family.noticeConnectionsText).font(.footnote).foregroundStyle(.secondary)
                Button { confirms = true } label: {
                    HStack(spacing: 8) {
                        if busy { ProgressView() } else { Image(systemName: "bolt.horizontal.circle") }
                        Text(L.Family.noticeDisconnectAll)
                    }
                    .frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.glass)
                .controlSize(.large)
                .disabled(busy)
            }
            .multilineTextAlignment(.leading)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.top, 8)
        }
    }

    /// ChatGPT: a bot glyph on green; Claude: sparkles on orange; any other assistant a neutral glyph (IA `AssistantTile`).
    private func assistantTile(_ assistant: String) -> some View {
        switch assistant {
        case "chatgpt": IconTile(symbol: "bubble.left.and.text.bubble.right.fill", color: Color(tile: .green))
        case "claude": IconTile(symbol: "sparkles", color: Color(tile: .orange))
        default: IconTile(symbol: "link", color: Color(tile: .gray))
        }
    }

    private func run() async {
        busy = true
        defer { busy = false }
        do {
            try await disconnectAll()
            disconnected = true
            remaining = []
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
