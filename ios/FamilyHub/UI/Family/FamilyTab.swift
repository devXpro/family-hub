import HubKit
import SwiftUI

/// The Семья tab's root (F1). A placeholder with the parts A1 owns: the person, the «Хаб» row (S1) and «Выйти».
/// Package A3 replaces this view, keeping its name, and keeps those three rows in F1.
struct FamilyTab: View {
    @Environment(ActiveHub.self) private var hub
    @State private var path: [FamilyRoute] = DebugLaunch.familyPath

    var body: some View {
        NavigationStack(path: $path) {
            List {
                Section {
                    if let me = hub.me {
                        PersonRow(me: me)
                    }
                    NavigationLink(value: FamilyRoute.hub) {
                        HubRow(name: hub.document?.name ?? hub.saved.name, origin: hub.origin)
                    }
                }
                Section {
                    TabPlaceholder(symbol: "person.2")
                        .listRowBackground(Color.clear)
                }
                Section {
                    SignOutRow()
                }
            }
            .navigationTitle(Text(verbatim: hub.me?.account.name ?? hub.saved.name))
            .navigationDestination(for: FamilyRoute.self) { route in
                switch route {
                case .hub: HubSettingsView()
                }
            }
        }
    }
}

/// The pages Семья pushes that A1 owns.
enum FamilyRoute: Hashable {
    /// S1 «Хаб».
    case hub
}

/// The signed-in person: initials, name, role.
struct PersonRow: View {
    let me: Me

    var body: some View {
        HStack(spacing: 12) {
            Text(verbatim: initials)
                .font(.headline)
                .foregroundStyle(.white)
                .frame(width: 44, height: 44)
                .background(Circle().fill(Color.accentColor.gradient))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: me.person.name).font(.headline)
                Text(role).font(.subheadline).foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var initials: String {
        me.person.name.split(separator: " ").prefix(2).compactMap(\.first).map(String.init).joined()
    }

    private var role: String {
        let role = String(localized: me.person.role == .owner ? L.roleOwner : L.roleMember)
        return me.person.superadmin ? "\(role) · \(String(localized: L.roleSuperadmin))" : role
    }
}

/// F1's «Выйти»: signs out of the active hub on this iPhone, then O7 for it.
struct SignOutRow: View {
    @Environment(ActiveHub.self) private var hub
    @State private var busy = false

    var body: some View {
        Button(role: .destructive) {
            busy = true
            Task {
                await hub.signOut()
                busy = false
            }
        } label: {
            HStack {
                Spacer()
                if busy { ProgressView() } else { Text(L.signOut) }
                Spacer()
            }
        }
        .disabled(busy)
    }
}
