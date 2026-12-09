import Foundation
import HubKit

// The module tabs of the tab bar (docs/CONTRACT.md, "Tabs"): which modules have one, and their label and symbol. The
// list comes from `GET /api/account` (`ActiveHub.moduleTabs`); the document each tab shows is read by `ModuleTabModel`.

/// The app's language as a BCP 47 tag ("ru", "pt-BR", "zh-Hans"): the language its strings resolve in, which the hub
/// passes to a module as `?lang=` and the tab's label is picked by.
enum AppLanguage {
    static var tag: String { Bundle.main.preferredLocalizations.first ?? "en" }
}

/// A module's entry in the tab bar.
struct ModuleTabItem: Identifiable, Hashable, Sendable {
    /// The module's id.
    let id: String
    /// `tab.title` in the app's language, else English (the manifest's own fallback chain), else the module's name.
    let label: String
    /// The SF Symbol of `tab.icon`; a neutral one for an icon this app does not know (a newer hub's).
    let symbol: String

    /// The symbol of a tab whose icon this app does not know.
    static let unknownSymbol = "rectangle.grid.1x2"

    /// The tabs of an account's modules, in the account's order: the modules that are switched on and declare a tab.
    /// (A module that is off answers its tab with `module_off`, so it has none in the bar.)
    static func list(_ modules: [AccountModule], language: String) -> [ModuleTabItem] {
        modules.compactMap { module in
            guard module.enabled, let tab = module.tab else { return nil }
            let label = tab.label(language)
            return ModuleTabItem(id: module.id, label: label.isEmpty ? module.name : label,
                                 symbol: tab.sfSymbol ?? unknownSymbol)
        }
    }
}
