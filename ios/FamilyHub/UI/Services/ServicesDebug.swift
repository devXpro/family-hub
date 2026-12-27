import Foundation

/// DEBUG launch arguments of the Сервисы tab, for checks by hand and screenshots (Release ignores them), next to the
/// app's own (`App/DebugLaunch.swift`):
///
/// - `-servicesOpen <module id>`: pushes that service's page (C2);
/// - `-servicesConnect <module id>`: the same page with its "Connect to an assistant" section open (the address, the
///   Connect buttons and the connections);
/// - `-servicesScreen <module id>`: pushes that module's screen (what "Open" and a notification for an unpinned tab do), over the
///   service's page when `-servicesOpen` names it too;
/// - `-servicesBundle page|connect|sheet`: pushes the «all in one» page; `connect` opens its connect section, `sheet` also
///   ChatGPT's sheet;
/// - `-servicesSheet setup|browser-key|chatgpt|access`: on that page, opens the setup sheet (C3), the browser-key step,
///   ChatGPT's sheet or the owner's "Who can use it" sheet.
enum ServicesDebug {
    /// The tab's stack at launch.
    static var path: [ServicesRoute] {
        #if DEBUG
        let defaults = UserDefaults.standard
        let service = (defaults.string(forKey: "servicesOpen") ?? defaults.string(forKey: "servicesConnect"))
            .map { [ServicesRoute.service($0)] } ?? []
        return service + (defaults.string(forKey: "servicesScreen").map { [.screen($0)] } ?? [])
            + (defaults.string(forKey: "servicesBundle") != nil ? [.bundle] : [])
        #else
        []
        #endif
    }

    #if DEBUG
    /// `-servicesBundle connect|sheet`: the bundle's page starts with its connect section open.
    static var opensBundleConnect: Bool { ["connect", "sheet"].contains(UserDefaults.standard.string(forKey: "servicesBundle")) }

    /// `-servicesBundle sheet`: ChatGPT's sheet of the bundle opens at once.
    static var opensBundleSheet: Bool { UserDefaults.standard.string(forKey: "servicesBundle") == "sheet" }

    /// `-servicesConnect` names this service: its page starts with the connect section open.
    static func opensConnect(_ id: String) -> Bool {
        UserDefaults.standard.string(forKey: "servicesConnect") == id
    }

    /// Opens the sheet `-servicesSheet` names on the page `-servicesOpen` pushed, once the services are read.
    @MainActor
    static func stage(model: ServicesModel, id: String, connector: AssistantConnector?, openSetup: () -> Void,
                      openAccess: () -> Void) async {
        guard UserDefaults.standard.string(forKey: "servicesOpen") == id,
              let sheet = UserDefaults.standard.string(forKey: "servicesSheet") else { return }
        for _ in 0..<100 where model.account == nil {
            try? await Task.sleep(for: .milliseconds(50))
        }
        guard let card = model.cards.first(where: { $0.id == id }) else { return }
        try? await Task.sleep(for: .milliseconds(300))
        switch sheet {
        case "setup":
            openSetup()
        case "access":
            openAccess()
        case "browser-key":
            connector?.pending = AssistantConnector.Pending(assistant: .claude, card: card)
        case "chatgpt":
            connector?.showChatGPT(card)
        default:
            break
        }
    }
    #endif
}
