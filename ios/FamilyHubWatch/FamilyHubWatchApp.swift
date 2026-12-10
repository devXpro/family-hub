import SwiftUI

@main
struct FamilyHubWatchApp: App {
    /// The watch's alert token and the notification centre's delegate.
    @WKApplicationDelegateAdaptor private var delegate: WatchAppDelegate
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
