import HubKit
import SwiftUI

@main
struct FamilyHubApp: App {
    @State private var model: AppModel
    @AppStorage(AppearanceSetting.key) private var appearance = AppearanceSetting.system.rawValue

    init() {
        #if DEBUG
        let model = DebugLaunch.makeModel() ?? AppModel(env: .live())
        #else
        let model = AppModel(env: .live())
        #endif
        _model = State(initialValue: model)
    }

    /// As the host of the unit tests the app stays idle: the tests build their own models.
    private static let isTesting = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                .preferredColorScheme(DebugLaunch.appearance ?? AppearanceSetting(rawValue: appearance)?.scheme)
                .task {
                    guard !Self.isTesting else { return }
                    #if DEBUG
                    if DebugLaunch.isFake {
                        await DebugLaunch.stage(model)
                        return
                    }
                    #endif
                    await model.start()
                }
                // familyhub://open?hub=…[&kind=…]
                .onOpenURL { url in model.open(url: url) }
                // https://<built-in domain>/join#t=…
                .onContinueUserActivity(NSUserActivityTypeBrowsingWeb) { activity in
                    if let url = activity.webpageURL { model.open(url: url) }
                }
        }
    }
}
