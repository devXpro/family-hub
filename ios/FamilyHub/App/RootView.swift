import SwiftUI

/// The placeholder root of the first builds; the app's shell replaces it.
struct RootView: View {
    var body: some View {
        ContentUnavailableView {
            Label {
                Text(verbatim: "Family Hub")
            } icon: {
                Image(systemName: "house.fill")
            }
        } description: {
            Text("Signing in to your hub comes in the next build.",
                 comment: "The placeholder screen of the first builds, under the app's name. One sentence.")
        }
    }
}

#Preview {
    RootView()
}
