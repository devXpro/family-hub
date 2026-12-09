import Foundation

/// DEBUG launch argument of the module tabs, for screenshots (Release ignores it), next to the app's own
/// (`App/DebugLaunch.swift`):
///
/// - `-fakeTabConfirm <module>:<section>:<row>:<action>`: once that module's tab has its document, asks the action's
///   `confirm` question, as a swipe would (for example `school:messages:m1:delete`).
enum ModuleTabDebug {
    #if DEBUG
    @MainActor
    static func stage(_ model: ModuleTabModel) async {
        guard let spec = UserDefaults.standard.string(forKey: "fakeTabConfirm") else { return }
        let parts = spec.split(separator: ":").map(String.init)
        guard parts.count == 4, parts[0] == model.moduleID else { return }
        for _ in 0..<100 where model.document == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        guard let row = model.screen?.row(section: parts[1], row: parts[2]),
              let action = row.actions.first(where: { $0.id == parts[3] }) else { return }
        try? await Task.sleep(for: .milliseconds(300))
        model.choose(action, on: row)
    }
    #endif
}
