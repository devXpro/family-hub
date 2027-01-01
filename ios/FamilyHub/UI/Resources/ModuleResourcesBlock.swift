import HubKit
import SwiftUI

/// The «Ресурсы» block on a module's admin page: its memory against its containers' limits, its CPU, its disk, its
/// containers, and «Все ресурсы ›» to the page. Its place is there from the page's first frame: while the deployer takes
/// its time, or does not answer, the numbers are dashes. Nothing for a module the deployer does not know (404).
struct ModuleResourcesSection: View {
    @Environment(ActiveHub.self) private var hub
    let moduleID: String
    let keeper: RowKeeper

    var body: some View {
        let answer = hub.data[.moduleResources(moduleID)]
        if answer != nil || !hub.data.isAnswered(.moduleResources(moduleID)) {
            Section {
                LabeledContent { Text(verbatim: answer.map(Self.memory) ?? "—") } label: { Text(L.Res.memory) }
                LabeledContent { Text(verbatim: answer.map { ResFormat.cpu($0.cpu) } ?? "—") } label: { Text(L.Res.cpu) }
                if let answer {
                    if let disk = answer.disk { diskRow(disk) }
                    ForEach(answer.containers) { ResContainerRow(container: $0, keeper: keeper) }
                }
                ScreenLink(AdminRoute.resources(.modules), screen: .resources) { Text(L.Res.allResources) }
                    .accessibilityIdentifier("module.resources.all")
            } header: {
                Text(L.Res.title)
            }
            .monospacedDigit()
        }
    }

    private static func memory(_ r: ModuleResources) -> String {
        r.memLimit > 0 ? String(localized: L.Res.shareOf(ResFormat.mem(r.mem), ResFormat.mem(r.memLimit))) : ResFormat.mem(r.mem)
    }

    private func diskRow(_ disk: ModuleDisk) -> some View {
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
}
