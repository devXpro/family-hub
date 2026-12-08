import Foundation

// The words of the hub's settings (IA S1, S3) and the shell (IA §1.2).

extension L {
    static var hubTitle: LocalizedStringResource {
        .init("ios.hub.title", defaultValue: "Hub", comment: "Title of the hub's settings page, and the row in Family that opens it. Short.")
    }

    static var hubName: LocalizedStringResource {
        .init("ios.hub.name", defaultValue: "Name", comment: "Hub settings: the row with the hub's name. Short.")
    }

    static var hubAddress: LocalizedStringResource {
        .init("ios.hub.address", defaultValue: "Address", comment: "Hub settings: the row with the hub's web address. Short.")
    }

    static var hubVersion: LocalizedStringResource {
        .init("ios.hub.version", defaultValue: "Version", comment: "Hub settings: the row with the hub's version. Short.")
    }

    static var hubHubs: LocalizedStringResource {
        .init("ios.hub.hubs", defaultValue: "Hubs on this iPhone", comment: "Hub settings: header of the list of saved hubs.")
    }

    static var hubSignedOut: LocalizedStringResource {
        .init("ios.hub.signed_out", defaultValue: "Not signed in", comment: "Hub settings: under a saved hub without a session. Short.")
    }

    static var hubAdd: LocalizedStringResource {
        .init("ios.hub.add", defaultValue: "Add a hub", comment: "Hub settings: the row that adds another hub (scan, link). Short.")
    }

    static var hubFooter: LocalizedStringResource {
        .init("ios.hub.footer", defaultValue: "A hub's address comes with the link you joined by.",
              comment: "Hub settings: footer under the list of hubs.")
    }

    static var hubRemove: LocalizedStringResource {
        .init("ios.hub.remove", defaultValue: "Remove", comment: "Swipe action and dialog button: removes a hub from this iPhone. Short.")
    }

    static func hubRemoveConfirm(_ hub: String) -> LocalizedStringResource {
        .init("ios.hub.remove.confirm", defaultValue: "Remove \(hub) from this iPhone?",
              comment: "Dialog title before removing a hub. The placeholder is the hub's address.")
    }

    static var hubRemoveText: LocalizedStringResource {
        .init("ios.hub.remove.text",
              defaultValue: "You'll be signed out of it here. Your account on the hub stays; a device link brings it back.",
              comment: "Dialog text before removing a hub.")
    }

    static var signOut: LocalizedStringResource {
        .init("account.logout", defaultValue: "Sign out", comment: "Red row in Family: signs out of this hub on this iPhone. Short.")
    }

    static var tabServices: LocalizedStringResource {
        .init("tab.connect", defaultValue: "Services", comment: "Tab bar: the services tab. One short word.")
    }

    static var tabFamily: LocalizedStringResource {
        .init("tab.account", defaultValue: "Family", comment: "Tab bar: the family tab. One short word.")
    }

    static var tabAdmin: LocalizedStringResource {
        .init("tab.admin", defaultValue: "Admin", comment: "Tab bar: the hub administrator's tab. One short word.")
    }

    static var placeholderText: LocalizedStringResource {
        .init("ios.placeholder.text", defaultValue: "This section comes in the next build.",
              comment: "A tab whose screens are not built yet (test builds only). One sentence.")
    }

    static var roleMember: LocalizedStringResource {
        .init("role.member", defaultValue: "Family member", comment: "A person's role, under their name. Short.")
    }

    static var roleOwner: LocalizedStringResource {
        .init("role.owner", defaultValue: "Family owner", comment: "A person's role, under their name. Short.")
    }

    static var roleSuperadmin: LocalizedStringResource {
        .init("role.superadmin", defaultValue: "Hub administrator", comment: "Added to the role of the hub's administrator. Short.")
    }
}
