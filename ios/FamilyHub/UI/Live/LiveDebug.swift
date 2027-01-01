#if DEBUG
import Foundation
import HubKit

/// DEBUG launch arguments of the screen viewer, with `-fakeHub` (DebugLaunch): the fake hub gets the mock-ups' browser
/// module and its live session, and the viewer opens on it as a push would.
///
/// - `-fakeLive connecting|live|typing|replaced|done|expired|ended|idle|noaccess|gone|unavailable|reconnecting|`
///   `old-hub|watch|handoff|agent`: the session's script (`FakeLiveScript`): `connecting` never sends `meta`; the end states
///   come about a second after the first frame (`gone` is the hub's 4004); `reconnecting` drops the line and refuses
///   every new upgrade; `old-hub` is a hub without `live` in discovery (the module's tab opens instead); `watch` is a
///   watch screen (empty title,
///   `watching`; «Взять управление» → `live`, «Готово» → `watching` again), and `handoff` the same whose assistant
///   asks for the person about 2.5 s after the first frame; `agent` a watch screen whose assistant clicks the page (a
///   `tap`) with every frame. On every live script a `navigate` to `refused.example` is refused (`address_refused`).
/// - `-fakeLiveFrame <path>`: the JPEG every frame carries (the mock-ups' `live-frame.jpg`); else a drawn page.
/// - `-fakeLiveWords person`: the session's title of a screen the person opened themself; else a hand-off's (the
///   hub sends it as its first `session` message: fixtures of the module's words, in the app's language).
/// - `-fakeLiveLog <path>`: what the viewer sends the fake module, one JSON message a line.
/// - `-fakeLiveApns <path>`: also writes an `xcrun simctl push` payload of «Браузер ждёт вас» (its words in the clear,
///   as the extension would show them, and the sealed payload with `live`) to that file; needs `-fakePush demo`.
enum LiveDebug {
    static let session = "l-0123456789abcdef"
    static let module = "browser"

    private static func arg(_ key: String) -> String? { UserDefaults.standard.string(forKey: key) }

    static var state: String? { arg("fakeLive") }

    /// A watch screen: its title is empty (the hub's strip says what happens).
    static var watches: Bool { state == "watch" || state == "handoff" || state == "agent" }

    /// `typing` (L03): the keyboard up by hand once the screen is live.
    static var typing: Bool { state == "typing" }

    /// The session's title as the module writes it, in the app's language (the mock-ups' words; UI0 §7.7).
    static var words: String {
        let ru = Locale.preferredLanguages.first?.hasPrefix("ru") == true
        if arg("fakeLiveWords") == "person" {
            return ru ? "Экран открыли вы: ассистент ждёт, пока вы его не закроете."
                      : "You opened the screen: your assistant waits until you close it."
        }
        return ru ? "Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»"
                  : "Your assistant says: “Solve the captcha on shop.example.net and tap Done”"
    }

    static func script(for state: String) -> FakeLiveScript {
        let after = Duration.milliseconds(1200)
        switch state {
        case "connecting": return .silent
        case "replaced": return .ends(state: nil, code: LiveClose.replaced, reason: "", after: after)
        case "done": return .ends(state: "done", code: LiveClose.ended, reason: "over", after: after)
        case "expired": return .ends(state: nil, code: LiveClose.expired, reason: "", after: after)
        case "ended": return .ends(state: nil, code: LiveClose.ended, reason: "over", after: after)
        case "idle": return .ends(state: nil, code: LiveClose.limits, reason: "idle", after: after)
        case "noaccess": return .ends(state: nil, code: LiveClose.access, reason: "", after: after)
        case "gone": return .ends(state: nil, code: LiveClose.unknown, reason: "", after: after)
        case "unavailable": return .ends(state: nil, code: LiveClose.unavailable, reason: "", after: after)
        case "reconnecting": return .drops(after: after)
        case "watch": return .watch(handoffAfter: nil)
        case "handoff": return .watch(handoffAfter: .milliseconds(2500))
        case "agent": return .agent
        default: return .live
        }
    }

    /// Before the hub is seeded: the module, the frame, the script.
    static func prepare(_ hub: FakeHub) async {
        guard let state else { return }
        // Each launch starts as the first one: where an earlier test left the stick, or its screen's shape, is not its.
        for key in [LiveStick.cornerKey, LiveShape.key(module)] { UserDefaults.standard.removeObject(forKey: key) }
        await hub.installLiveModule(id: module, name: moduleName)
        if let path = arg("fakeLiveFrame"), let jpeg = FileManager.default.contents(atPath: path) {
            await hub.setLiveFrame(jpeg)
        }
        await hub.setLiveTitle(watches ? "" : words)
        await hub.setLiveScript(script(for: state))
        if state == "old-hub" { await hub.update { $0.live = false } }
        if let path = arg("fakeLiveLog") { logInputs(hub, to: URL(fileURLWithPath: path)) }
    }

    /// `-fakeLiveLog <path>`: what the viewer sent the fake module, one JSON message a line, written as it comes (the
    /// UI tests' record).
    private static func logInputs(_ hub: FakeHub, to file: URL) {
        Task.detached(priority: .utility) {
            var written = 0
            while true {
                let inputs = await hub.liveInputs()
                if inputs.count != written {
                    written = inputs.count
                    let text = inputs.compactMap(\.json).joined(separator: "\n") + "\n"
                    try? text.write(to: file, atomically: true, encoding: .utf8)
                }
                try? await Task.sleep(for: .milliseconds(150))
            }
        }
    }

    /// Once the tabs show: the viewer opens, as a tap on the push does.
    @MainActor static func open(_ model: AppModel, hub: FakeHub) async {
        guard state != nil else { return }
        if let path = arg("fakeLiveApns") { await writePush(model, hub: hub, to: path) }
        await model.openLive(module: module, session: session, moduleName: moduleName)
    }

    /// The module's name as a push's `module_name` says it.
    static var moduleName: String { Locale.preferredLanguages.first?.hasPrefix("ru") == true ? "Браузер" : "Browser" }

    /// The live alert as an `xcrun simctl push` payload, sealed to this iPhone's entry on the fake hub.
    @MainActor private static func writePush(_ model: AppModel, hub: FakeHub, to path: String) async {
        await model.push.registrar.idle()
        guard let entry = try? model.push.parts.store.allEntries()
            .first(where: { $0.origin == hub.origin && $0.platform == .ios })
        else { return }
        let ru = Locale.preferredLanguages.first?.hasPrefix("ru") == true
        let title = ru ? "Браузер ждёт вас" : "The browser needs you"
        let body = words
        let payload = PushPayload(hub: hub.origin.string, kind: .alert, id: "ntf_live0000000000001", module: module,
                                  moduleName: ru ? "Браузер" : "Browser", title: title, body: body, live: session,
                                  urgent: true, t0: Int64(Date().timeIntervalSince1970 * 1000))
        guard let sealed = try? PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle,
                                              device: entry.deviceID)
        else { return }
        let apns: [String: Any] = [
            "Simulator Target Bundle": PushConfig.appBundle,
            "aps": ["alert": ["title": title, "body": body], "sound": "default", "mutable-content": 1,
                    "interruption-level": "time-sensitive"],
            "r": entry.deviceID, "s": sealed,
        ]
        if let data = try? JSONSerialization.data(withJSONObject: apns, options: [.prettyPrinted, .sortedKeys]) {
            try? data.write(to: URL(fileURLWithPath: path))
        }
    }
}
#endif
