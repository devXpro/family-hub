import SwiftUI

/// The Сервисы tab's root (C1). A placeholder: package A2 replaces this view, keeping its name.
struct ServicesTab: View {
    var body: some View {
        NavigationStack {
            TabPlaceholder(symbol: "square.grid.2x2")
                .navigationTitle(Text(L.tabServices))
        }
    }
}
