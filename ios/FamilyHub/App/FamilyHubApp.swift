import HubKit
import SwiftUI

@main
struct FamilyHubApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model: AppModel
    @AppStorage(AppearanceSetting.key) private var appearance = AppearanceSetting.system.rawValue

    init() {
        #if DEBUG
        FilmLog.start()
        let model = DebugLaunch.makeModel() ?? AppModel(env: .live())
        #else
        let model = AppModel(env: .live())
        #endif
        _model = State(initialValue: model)
        // A tap on an alert (also the one that launched the app) goes to the model's pushes.
        NotificationRouter.onTap = { info in Task { await model.push.openNotification(info) } }
        // A confirmation already on screen (or one a form's sheet waits for) shows no banner in front.
        NotificationRouter.hidesBanner = { info in model.push.hidesBanner(info) }
    }

    /// As the host of the unit tests the app stays idle: the tests build their own models.
    private static let isTesting = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil

    var body: some Scene {
        WindowGroup {
            AppRoot()
                .environment(model)
                .preferredColorScheme(DebugLaunch.appearance ?? AppearanceSetting(rawValue: appearance)?.scheme)
                .task {
                    guard !Self.isTesting else { return }
                    #if DEBUG
                    if DebugLaunch.isFake {
                        await DebugLaunch.stage(model)
                        return
                    }
                    if DebugLaunch.opensDemo {
                        await DebugLaunch.stageDemo(model)
                        return
                    }
                    #endif
                    await model.start()
                }
                // familyhub://open?hub=…[&kind=…]; the app has no universal links
                .onOpenURL { url in model.open(url: url) }
        }
    }
}
