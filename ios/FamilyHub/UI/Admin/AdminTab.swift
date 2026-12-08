import SwiftUI

/// The Управление tab's root (A1, the superadmin only). A placeholder: package A4 replaces this view, keeping its name.
struct AdminTab: View {
    var body: some View {
        NavigationStack {
            TabPlaceholder(symbol: "shield.lefthalf.filled")
                .navigationTitle(Text(L.tabAdmin))
        }
    }
}
