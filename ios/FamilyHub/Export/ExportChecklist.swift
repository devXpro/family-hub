import HubKit
import SwiftUI

// The checklist of a document export action: the module's logins as a plain native list with a checkmark each
// (titles, subtitles), "Select all" in the bar, at most 50 ticked, and the move button pinned at the bottom. Nothing
// secret is on it: the logins are opened only after the move's one Face ID.

struct ExportChecklistSheet: View {
    let model: ExportChecklistModel
    /// The move button: the ticked logins.
    let move: ([String]) async -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(Text(verbatim: model.title))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button { dismiss() } label: { Text(L.cancel) }
                            .accessibilityIdentifier("export.cancel")
                    }
                    if model.phase != .loading, !model.items.isEmpty {
                        ToolbarItem(placement: .primaryAction) {
                            Button { model.toggleAll() } label: {
                                Text(model.allTicked ? L.Export.deselectAll : L.Export.selectAll)
                            }
                            .disabled(model.phase == .moving)
                            .accessibilityIdentifier("export.all")
                        }
                    }
                }
        }
        .interactiveDismissDisabled(model.phase == .moving)
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        case .ready, .moving:
            if model.items.isEmpty {
                ContentUnavailableView { Text(L.Export.empty) }
            } else {
                list
            }
        }
    }

    private var list: some View {
        List {
            Section {
                ForEach(model.items) { item in
                    ExportChecklistRow(item: item, ticked: model.isTicked(item.id)) { model.toggle(item.id) }
                        .disabled(model.phase == .moving)
                }
            } footer: {
                Text(L.Export.limit(TabExportRequest.maxIDs))
            }
        }
        .listStyle(.insetGrouped)
        .pinnedBottomBar {
            Button {
                Task { await move(model.tickedIDs) }
            } label: {
                Group {
                    if model.phase == .moving {
                        ProgressView().tint(.white)
                    } else {
                        Text(L.Export.move(model.ticked.count)).font(.headline)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 30)
                .onAccent()
            }
            .accentFilledButton()
            .controlSize(.large)
            .disabled(model.ticked.isEmpty || model.phase == .moving)
            .padding(.horizontal, 24)
            .padding(.bottom, 8)
            .accessibilityIdentifier("export.move")
        }
    }
}

/// One login: its title and subtitle, and a checkmark when it is ticked.
private struct ExportChecklistRow: View {
    let item: TabExportListItem
    let ticked: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 12) {
                Image(systemName: ticked ? "checkmark.circle.fill" : "circle")
                    .font(.title3)
                    .foregroundStyle(ticked ? Color.accentColor : Color.secondary)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: item.title).foregroundStyle(.primary)
                    if let subtitle = item.subtitle {
                        Text(verbatim: subtitle).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(ticked ? .isSelected : [])
        .accessibilityIdentifier("export.row.\(item.id)")
    }
}
