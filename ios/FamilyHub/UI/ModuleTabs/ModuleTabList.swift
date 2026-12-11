import Foundation
import HubKit

// The module tabs (docs/CONTRACT.md, "Tabs"): which modules have one, and their label and symbol. The list comes from
// `GET /api/account` (`ActiveHub.moduleScreens`); the tab bar holds the pinned ones (`ActiveHub.moduleTabs`, from a hub
// whose discovery says `tab_pins`; an older hub has no pins, and every module's tab is in the bar); the document each
// tab shows is read by `ModuleTabModel`.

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
    /// The tab is in the person's tab bar: pinned by them, or every tab on a hub without pins. The others are reached
    /// from their service's page ("Open").
    var pinned = true

    /// The symbol of a tab whose icon this app does not know.
    static let unknownSymbol = "rectangle.grid.1x2"

    /// The tabs of an account's modules, in the account's order: the modules that are switched on and declare a tab.
    /// (A module that is off answers its tab with `module_off`, so it has none.) With `pins` (the hub's discovery says
    /// `tab_pins`) a tab is `pinned` when the person pinned it, and a pin the hub did not send is off; without, every
    /// tab is pinned.
    static func list(_ modules: [AccountModule], language: String, pins: Bool = false) -> [ModuleTabItem] {
        modules.compactMap { module in
            guard module.enabled, let tab = module.tab else { return nil }
            let label = tab.label(language)
            return ModuleTabItem(id: module.id, label: label.isEmpty ? module.name : label,
                                 symbol: tab.sfSymbol ?? unknownSymbol, pinned: !pins || tab.pinned == true)
        }
    }

    /// What the tab bar holds of `items`.
    static func bar(_ items: [ModuleTabItem]) -> [ModuleTabItem] { items.filter(\.pinned) }

    /// Where a module is shown (a tapped notification, a link): its tab when the bar has one, else its screen in
    /// Services when it has a tab that is not pinned, else its service page.
    enum Destination: Equatable {
        case tab(String)
        case screen(String)
        case service(String)
    }

    /// `items` are every module's tab (`list`), not only the bar's.
    static func destination(for moduleID: String, in items: [ModuleTabItem]?) -> Destination {
        switch items?.first(where: { $0.id == moduleID }) {
        case let item? where item.pinned: .tab(moduleID)
        case .some: .screen(moduleID)
        case nil: .service(moduleID)
        }
    }
}
