import SwiftUI

@main
struct FamilyHubWatchApp: App {
    @State private var model: WatchAppModel

    init() {
        // The calls first: a VoIP push launches the app in the background, and the call must be reported to CallKit
        // inside the callback that brings it, so the provider and the registry exist before anything else.
        _model = State(initialValue: WatchAppModel.live())
    }

    var body: some Scene {
        WindowGroup {
            StatusView(model: model)
        }
    }
}
