#if DEBUG
import HubKit
import UIKit

/// DEBUG: what the film of the app needs to know from inside (ios/README.md, "The film"). With `-filmLog <path>` the app
/// appends a line per event to that file, `<wall clock, ms> <event>`: every finger that lands (`touch <x> <y>`, in
/// points) and lifts (`lift`), the keyboard as it rises, every call of the fake hub (`call <name>` and `answer <name>`), and what `FlickerProbe`
/// records (a skeleton shown and gone). Nothing is drawn for it. With `-filmSync YES` the app shows nothing but three
/// magenta flashes, each with its time in the log: the film is set to the wall clock by them.
enum FilmLog {
    /// -1 while there is no `-filmLog`.
    private static let file: Int32 = {
        guard let path = UserDefaults.standard.string(forKey: "filmLog") else { return -1 }
        return open(path, O_WRONLY | O_APPEND | O_CREAT, 0o644)
    }()

    static var isOn: Bool { file >= 0 }

    static func note(_ event: String, at date: Date = Date()) {
        guard file >= 0 else { return }
        let line = "\(Int(date.timeIntervalSince1970 * 1000)) \(event)\n"
        _ = line.withCString { write(file, $0, strlen($0)) }
    }

    /// `-filmCue YES`: what a launch argument opens by itself (the viewer, a confirmation from a push, a notice) waits for
    /// the walk's word, the file `<log>.cue`, so the app is still on its screen when it opens.
    static func cue() async {
        guard isOn, UserDefaults.standard.bool(forKey: "filmCue"),
              let path = UserDefaults.standard.string(forKey: "filmLog").map({ $0 + ".cue" }) else { return }
        while !FileManager.default.fileExists(atPath: path) { try? await Task.sleep(for: .milliseconds(30)) }
        try? FileManager.default.removeItem(atPath: path)
        note("cue")
    }

    /// The hub's calls go to the log.
    static func listen(to hub: FakeHub) async {
        guard isOn else { return }
        await hub.setTrace { name, starts in note((starts ? "call " : "answer ") + name) }
    }

    @MainActor private static let windows = FilmWindows()

    /// Once at launch: the fingers on every window, or the flashes.
    @MainActor static func start() {
        guard isOn else { return }
        note("app")
        NotificationCenter.default.addObserver(windows, selector: #selector(FilmWindows.becameKey),
                                               name: UIWindow.didBecomeKeyNotification, object: nil)
        NotificationCenter.default.addObserver(windows, selector: #selector(FilmWindows.active),
                                               name: UIApplication.didBecomeActiveNotification, object: nil)
        NotificationCenter.default.addObserver(windows, selector: #selector(FilmWindows.keyboard),
                                               name: UIResponder.keyboardWillShowNotification, object: nil)
    }
}

/// Every window the app opens gets the note of its fingers, or the launch gets its flashes.
@MainActor
private final class FilmWindows: NSObject {
    private var sync: FilmSync?

    @objc func active() { FilmLog.note("active") }
    @objc func keyboard() { FilmLog.note("keyboard up") }

    @objc func becameKey(_ n: Notification) {
        guard let window = n.object as? UIWindow else { return }
        if UserDefaults.standard.bool(forKey: "filmSync") {
            if sync == nil, let scene = window.windowScene { sync = FilmSync(scene) }
        } else if window.gestureRecognizers?.contains(where: { $0 is TouchNote }) != true {
            window.addGestureRecognizer(TouchNote())
        }
    }
}

/// Sees every finger and never takes one.
private final class TouchNote: UIGestureRecognizer, UIGestureRecognizerDelegate {
    init() {
        super.init(target: nil, action: nil)
        cancelsTouchesInView = false
        delaysTouchesEnded = false
        delegate = self
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        guard let p = touches.first?.location(in: nil) else { return }
        FilmLog.note("touch \(Int(p.x)) \(Int(p.y))")
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        FilmLog.note("lift")
        state = .failed
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) { state = .failed }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
}

/// A black screen that flashes magenta three times (400 ms on, 400 ms off), then says `sync done`.
@MainActor
private final class FilmSync: NSObject {
    private let window: UIWindow
    private var link: CADisplayLink?
    private var from: CFTimeInterval?
    private var step = 0

    init(_ scene: UIWindowScene) {
        window = UIWindow(windowScene: scene)
        super.init()
        window.windowLevel = .alert + 1
        window.backgroundColor = .black
        window.isHidden = false
        link = CADisplayLink(target: self, selector: #selector(tick))
        link?.add(to: .main, forMode: .common)
    }

    @objc private func tick(_ link: CADisplayLink) {
        let start = from ?? link.timestamp
        from = start
        // The first change comes after 1.2 s: the launch's own animation is over.
        guard link.timestamp - start >= 1.2 + Double(step) * 0.4 else { return }
        let on = step % 2 == 0
        window.backgroundColor = on ? UIColor(red: 1, green: 0, blue: 1, alpha: 1) : .black
        FilmLog.note("sync \(on ? "on" : "off")", at: Date(timeIntervalSinceNow: link.targetTimestamp - CACurrentMediaTime()))
        step += 1
        guard step == 6 else { return }
        self.link?.invalidate()
        FilmLog.note("sync done")
    }
}
#endif
