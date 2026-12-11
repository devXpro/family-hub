import HubKit
import SwiftUI

/// S1 «Хаб»: the active hub's name, address and version, its website, and the hubs on this iPhone (switch, remove,
/// add).
struct HubSettingsView: View {
    @Environment(AppModel.self) private var model
    @Environment(ActiveHub.self) private var hub
    @Environment(\.openURL) private var openURL
    @State private var signedIn: Set<HubOrigin> = []
    @State private var removing: SavedHub?

    var body: some View {
        List {
            Section {
                LabeledContent {
                    Text(verbatim: hub.document?.name ?? "—")
                } label: {
                    Text(L.hubName)
                }
                LabeledContent {
                    Text(verbatim: hub.origin.string)
                        .font(.body.monospaced())
                        .readableLineLimit(1)
                        .truncationMode(.middle)
                } label: {
                    Text(L.hubAddress)
                }
                .contextMenu {
                    Button {
                        UIPasteboard.general.string = hub.origin.string
                        model.showToast(L.copied, symbol: "doc.on.doc.fill", haptic: nil)
                    } label: {
                        Label { Text(L.copy) } icon: { Image(systemName: "doc.on.doc") }
                    }
                }
                LabeledContent {
                    Text(verbatim: hub.document?.version ?? "—")
                } label: {
                    Text(L.hubVersion)
                }
                Button { openURL(hub.origin.url) } label: { Text(L.openWeb) }
            }

            Section {
                ForEach(model.hubs) { saved in
                    Button {
                        Task { await model.activate(saved) }
                    } label: {
                        HStack {
                            HubRow(name: saved.name, origin: saved.origin,
                                   subtitle: signedIn.contains(saved.origin) ? nil : Text(L.hubSignedOut))
                            if saved.origin == hub.origin {
                                Image(systemName: "checkmark")
                                    .font(.body.weight(.semibold))
                                    .foregroundStyle(.tint)
                                    .accessibilityHidden(true)
                            }
                        }
                    }
                    .foregroundStyle(.primary)
                    .accessibilityAddTraits(saved.origin == hub.origin ? .isSelected : [])
                    .swipeActions {
                        // Red, not the destructive role: that role deletes the row from the list at once, closing
                        // the question's popover anchored to it; the row goes when the hub is removed.
                        Button { removing = saved } label: { Text(L.hubRemove) }
                            .tint(.red)
                    }
                    .confirmationDialog(Text(L.hubRemoveConfirm(saved.origin.string)),
                                        isPresented: removalShown(saved), titleVisibility: .visible) {
                        Button(role: .destructive) {
                            Task { await model.remove(saved) }
                        } label: {
                            Text(L.hubRemove)
                        }
                    } message: {
                        Text(L.hubRemoveText)
                    }
                }
                Button { model.addHub() } label: {
                    Label { Text(L.hubAdd) } icon: { Image(systemName: "plus.circle.fill") }
                }
            } header: {
                Text(L.hubHubs)
            } footer: {
                Text(L.hubFooter)
            }
        }
        .navigationTitle(Text(L.hubTitle))
        .navigationBarTitleDisplayMode(.inline)
        .task(id: model.hubs) {
            var found: Set<HubOrigin> = []
            for saved in model.hubs where await model.hasSession(saved) { found.insert(saved.origin) }
            signedIn = found
        }
    }

    private func removalShown(_ saved: SavedHub) -> Binding<Bool> {
        Binding(get: { removing?.origin == saved.origin }, set: { if !$0 { removing = nil } })
    }
}
