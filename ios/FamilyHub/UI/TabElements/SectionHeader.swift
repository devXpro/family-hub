import HubKit
import SwiftUI

/// A section's header: its title and, for a section with `search` (UI0 §1.3, BB2), a magnifier at the header's
/// trailing end with a 44 pt target, which opens the section's own page with its search focused.
struct SectionHeader: View {
    let section: TabScreen.Section
    @Environment(\.drawsBars) private var drawsBars

    var body: some View {
        if let search = section.search {
            HStack(spacing: 8) {
                if let header = section.header { Text(verbatim: header) }
                Spacer(minLength: 8)
                NavigationLink(value: SectionPageRoute(section: section.id, focused: true)) {
                    Image(systemName: "magnifyingglass")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(Color.accentColor)
                        .opacity(drawsBars ? 0 : 1)
                        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                        .frame(width: 44, height: 44)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                // The glyph's right edge on the card's trailing inset; the target reaches past the header's height.
                .padding(.vertical, -12)
                .padding(.trailing, -12)
                .accessibilityLabel(search.placeholder.map { Text(verbatim: $0) } ?? Text(L.Tabs.search))
                .accessibilityIdentifier("sectionSearch.\(section.id)")
            }
        } else if let header = section.header {
            Text(verbatim: header)
        }
    }
}
