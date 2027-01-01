import Foundation
import Testing

/// The rule that keeps every screen whole («Screen = one frame», docs/DESIGN.md §4.1): a screen of the app never asks the
/// hub itself. What it draws is named in `Screens.swift` and read by `HubData`, all of it together. This test reads the
/// app's sources and fails on a new place that asks on its own: name the read in `HubReads.swift` and give it to the
/// screen, or, for what is not a screen's data, add the place below with its reason.
@Suite("Screens: nobody reads past HubData")
struct ScreenRuleTests {
    /// The hub's answers screens draw (`HubAPI`'s reads).
    private static let reads = [
        "me", "passkeys", "sessions", "deviceLinks", "account", "connections", "accountAudit", "moduleStatus", "moduleIcons",
        "moduleIcon", "bundle", "notifySettings", "devices", "tabPins", "tab", "tabPage", "tabPages", "form",
        "adminAccounts", "adminAudit", "adminModules", "keptModules", "release", "job", "allowlist", "alerts",
        "telegramSettings", "adminWorkers", "resources", "resourcesDisk", "moduleResources", "tunnel", "setup",
        "pendingConfirms", "confirmDocument", "tabExportList", "tabExportBundles",
    ]

    /// The places that ask by themselves, and why that draws no screen in pieces.
    private static let allowed: [String: Set<String>] = [
        // The session's first question, before there is anything to draw.
        "Model/ActiveHub.swift": ["me"],
        // The next page of the log, after a press on «Show more».
        "UI/Family/AuditView.swift": ["accountAudit", "adminAudit"],
        // A module's tab and its pages: one document per module, read by revision (`ModuleDocument`, `PageStore`).
        "UI/ModuleTabs/ModuleDocument.swift": ["tab", "tabPage", "tabPages"],
        // A form is read afresh each time it opens: its key and its values are never kept.
        "UI/ModuleTabs/ModuleFormModel.swift": ["form"],
        "UI/Services/SetupForm.swift": ["setup"],
        // What an action needs on its way, drawn nowhere.
        "UI/Services/ServicesModel.swift": ["setup"],
        "Export/ExportFlow.swift": ["tabExportList", "tabExportBundles", "devices"],
        // One confirmation by its one-time id, and the list behind the banner.
        "Confirm/ConfirmCenter.swift": ["confirmDocument", "pendingConfirms"],
        // A running job's own progress, until it ends: what it changed is read by `Screen.afterJob`.
        "UI/Admin/AdminJobs.swift": ["job"],
        // «Check again»: the deployer reads the repository anew, after a press.
        "UI/Admin/AdminStore.swift": ["release"],
    ]

    @Test func everyScreenReadsThroughHubData() throws {
        let app = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "../../../../FamilyHub").standardized
        let names = Self.reads.joined(separator: "|")
        let call = try Regex("\\$0\\.(\(names))\\(")
        var found: [String: Set<String>] = [:]
        let files = FileManager.default.enumerator(at: app, includingPropertiesForKeys: nil)
        while let file = files?.nextObject() as? URL {
            guard file.pathExtension == "swift" else { continue }
            let text = try String(contentsOf: file, encoding: .utf8)
            for match in text.matches(of: call) {
                let name = String(text[match.range].dropFirst(3).dropLast())
                found[String(file.path.dropFirst(app.path.count + 1)), default: []].insert(name)
            }
        }
        #expect(!found.isEmpty, "the app's sources are at \(app.path)")
        for (file, names) in found.sorted(by: { $0.key < $1.key }) {
            let new = names.subtracting(Self.allowed[file] ?? [])
            #expect(new.isEmpty, "\(file) asks the hub itself: \(new.sorted().joined(separator: ", "))")
        }
        for (file, names) in Self.allowed {
            let gone = names.subtracting(found[file] ?? [])
            #expect(gone.isEmpty, "\(file) no longer asks for \(gone.sorted().joined(separator: ", ")): take it off the list")
        }
    }
}
