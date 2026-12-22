import Foundation

// The words of «Всё в одном» (the bundle's row and page), in the Services table. Keys are `ios.bundle.*`; the
// quotation marks around a name come from `ServicesFormat.quote`.

extension L.Services {
    static var bundleTitle: LocalizedStringResource {
        .init("ios.bundle.title", defaultValue: "All in one", table: "Services",
              comment: "The name of the one connector that carries every service the person ticked (a row title, the page's title and name). Short.")
    }

    static var bundleSubtitle: LocalizedStringResource {
        .init("ios.bundle.subtitle", defaultValue: "One connector instead of many", table: "Services",
              comment: "The line under the bundle's name, on its row and its page.")
    }

    static var bundleCaption: LocalizedStringResource {
        .init("ios.bundle.caption", defaultValue: "If your assistant takes only one connector", table: "Services",
              comment: "Small caption above the bundle's row at the bottom of the Services list: for people whose assistant allows only one custom connector.")
    }

    static func bundleIntro(_ name: String) -> LocalizedStringResource {
        .init("ios.bundle.intro",
              defaultValue: "Connect them to ChatGPT or Claude — every service has its own address, and \(name) is one for all.",
              table: "Services",
              comment: "One line under the Services title when the bundle is shown. The placeholder is the bundle's name (\"All in one\"), already translated and without quotation marks: it never breaks across lines.")
    }

    static func bundleHeader(_ name: String) -> LocalizedStringResource {
        .init("ios.bundle.header", defaultValue: "What's in \(name)", table: "Services",
              comment: "Section header over the switches of the services in the bundle. The placeholder is the connector's name in quotation marks (\"Family Hub\"), a brand: keep it.")
    }

    static var bundleNew: LocalizedStringResource {
        .init("ios.bundle.new", defaultValue: "new", table: "Services",
              comment: "A small badge after a service's name: it appeared after the person last chose what the bundle holds, so it is switched off until they switch it on. Lowercase, one word.")
    }

    static var bundleHint: LocalizedStringResource {
        .init("ios.bundle.hint", defaultValue: "After changes, refresh the tool list in Claude or ChatGPT.", table: "Services",
              comment: "Footnote under the bundle's switches. Claude and ChatGPT are brands.")
    }

    static func bundleDuplicates(_ names: String, _ bundle: String) -> LocalizedStringResource {
        .init("ios.bundle.duplicates",
              defaultValue: "Already connected separately: \(names). If you turn on both them and \(bundle) in one chat, the tools will double up.",
              table: "Services",
              comment: "A calm notice at the top of the bundle's page. The first placeholder is a comma-separated list of services; the second is the bundle's name in quotation marks (\"All in one\").")
    }

    static func bundleNameLine(_ name: String) -> LocalizedStringResource {
        .init("ios.bundle.name_line", defaultValue: "In Claude and ChatGPT it is called \(name).", table: "Services",
              comment: "Above the bundle's address: the name the connector has in the assistants. The placeholder is the name in quotation marks (\"Family Hub\"), a brand: keep it. Claude and ChatGPT are brands.")
    }

    static var bundleNoneTicked: LocalizedStringResource {
        .init("ios.bundle.none", defaultValue: "Switch on at least one service to connect an assistant.", table: "Services",
              comment: "Under the dimmed Connect buttons of the bundle's page when every switch is off.")
    }

    static func bundleChatGPTStep2(_ name: String) -> LocalizedStringResource {
        .init("ios.bundle.chatgpt.step2",
              defaultValue: "Open Plugins, press “+” and choose “Add custom MCP server”. Enter the name \(name) and paste the address as the server URL:",
              table: "Services",
              comment: "Step 2 of 3 in the ChatGPT sheet of the bundle; the name and the address are shown right under it. «Plugins», «+» and «Add custom MCP server» are the English names of ChatGPT's own menu: keep them in English inside the quotation marks. The placeholder is the connector's name in quotation marks (\"Family Hub\"), a brand: keep it.")
    }

    static var bundleChatGPTName: LocalizedStringResource {
        .init("ios.bundle.chatgpt.name", defaultValue: "Name", table: "Services",
              comment: "Small label over the connector's name in the bundle's ChatGPT sheet (the name has its own copy button). Short.")
    }

    static func stepUpBundleAdd(_ module: String) -> LocalizedStringResource {
        .init("stepup.action.bundle_add", defaultValue: "add \(module) to “All in one”", table: "Services",
              comment: "The action in \"To …, confirm with Face ID or Touch ID.\", lowercase. The placeholder is the service's name in quotes; “All in one” is the bundle's name (translate it as the bundle's title is).")
    }

    static var bundlePending: LocalizedStringResource {
        .init("ios.bundle.pending", defaultValue: "Waiting for confirmation", table: "Services",
              comment: "VoiceOver value of a service's switch on the bundle's page while the hub has not confirmed the change yet.")
    }
}
