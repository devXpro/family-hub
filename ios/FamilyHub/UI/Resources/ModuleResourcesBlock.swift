import HubKit
import SwiftUI

/// The «Ресурсы» block on a module's admin page: its memory against its containers' limits, its CPU, its disk, its
/// containers, and «Все ресурсы ›» to the page. Read on show and every 10 s while the page is up; a hub without the
/// route (404), or a module the deployer does not know, draws nothing.
struct ModuleResourcesSection: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(\.scenePhase) private var scenePhase
    let moduleID: String
    @State private var answer: ModuleResources?

    var body: some View {
        Group {
            if let r = answer {
                Section {
                    LabeledContent {
                        Text(verbatim: r.memLimit > 0
                             ? String(localized: L.Res.shareOf(ResFormat.mem(r.mem), ResFormat.mem(r.memLimit)))
                             : ResFormat.mem(r.mem))
                    } label: { Text(L.Res.memory) }
                    LabeledContent { Text(verbatim: ResFormat.cpu(r.cpu)) } label: { Text(L.Res.cpu) }
                    if let disk = r.disk {
                        LabeledContent {
                            Text(verbatim: ResFormat.mem(disk.total))
                        } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(L.Res.tabDisk)
                                Text(verbatim: [String(localized: L.Res.diskImageShort(ResFormat.mem(disk.image))),
                                                disk.db > 0 ? String(localized: L.Res.diskDBShort(ResFormat.mem(disk.db))) : nil,
                                                disk.files > 0 ? String(localized: L.Res.diskFilesShort(ResFormat.mem(disk.files))) : nil]
                                    .compactMap { $0 }.joined(separator: " · "))
                                    .font(.subheadline).foregroundStyle(.secondary)
                            }
                        }
                    }
                    ForEach(r.containers) { ResContainerRow(container: $0) }
                    NavigationLink(value: AdminRoute.resources(.modules)) { Text(L.Res.allResources) }
                        .accessibilityIdentifier("module.resources.all")
                } header: {
                    Text(L.Res.title)
                }
                .monospacedDigit()
            }
        }
        .task(id: moduleID) {
            while !Task.isCancelled {
                if scenePhase == .active, !(await load()) { return }
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }

    /// False when the block has nothing to show here (no route, no such module): it stops asking.
    private func load() async -> Bool {
        do {
            answer = try await hub.call { [moduleID] in try await $0.moduleResources(moduleID: moduleID) }
            return true
        } catch let error as HubError where error.code == .notFound {
            answer = nil
            return false
        } catch {
            return true
        }
    }
}
