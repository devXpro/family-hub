import SwiftUI

/// The app's screens: the demo's when it runs, else the app's own. The demo's model is the `AppModel` of everything
/// under it.
struct AppRoot: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if let demo = model.demo {
            DemoRoot(demo: demo)
        } else {
            RootView()
        }
    }
}

/// The demo's screens: the app's own `RootView` on the demo's model, with every link explained instead of opened.
private struct DemoRoot: View {
    let demo: AppModel

    var body: some View {
        RootView()
            .environment(demo)
            .environment(\.openURL, OpenURLAction { _ in
                demo.explainDemo(L.Demo.cantOpenLink)
                return .handled
            })
            .id(ObjectIdentifier(demo))
    }
}

/// The «Demo» badge in the top bar of every tab's first screen, with the way out. Hidden by the DEBUG launch argument
/// `-demoBadge hidden` (store screenshots).
struct DemoBadgeItem: ToolbarContent {
    @Environment(AppModel.self) private var model

    var body: some ToolbarContent {
        if model.isDemo, !Self.isHidden {
            ToolbarItem(placement: .topBarLeading) {
                DemoBadge()
            }
        }
    }

    private static var isHidden: Bool {
        #if DEBUG
        UserDefaults.standard.string(forKey: "demoBadge") == "hidden"
        #else
        false
        #endif
    }
}

private struct DemoBadge: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Menu {
            Section {
                Button { model.leavesDemo?() } label: {
                    Label { Text(L.Demo.leave) } icon: { Image(systemName: "xmark.circle") }
                }
            } header: {
                Text(L.Demo.note)
            }
        } label: {
            Text(L.Demo.badge)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.warningText)
        }
        .accessibilityLabel(Text(L.Demo.badgeLabel))
        .accessibilityHint(Text(L.Demo.badgeHint))
    }
}
