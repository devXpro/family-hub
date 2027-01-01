import Foundation
import SwiftUI

/// DEBUG: what a screen committed on its way to the person («Screen = one frame»): `FlickerUITests` reads it to fail
/// on a screen drawn piece by piece. With `-flickerProbe <path>` the app appends a line per event to that file (a
/// page's phases, how a tap opened it, a toolbar item that came after the content, how long each placeholder stayed),
/// as `-fakeTabLog` does: nothing is drawn for it. Release builds and launches without the argument record nothing.
@MainActor
enum FlickerProbe {
    #if DEBUG
    private static let file: URL? = UserDefaults.standard.string(forKey: "flickerProbe").map { URL(filePath: $0) }
    static var isOn: Bool { file != nil || FilmLog.isOn }
    #endif

    /// A placeholder appeared, or went after `after`.
    static func placeholder(shown: Bool, after: Duration? = nil) {
        #if DEBUG
        guard isOn else { return }
        if shown {
            record("placeholder show")
        } else {
            record("placeholder hide ms=\(after.map(milliseconds) ?? 0)")
        }
        #endif
    }

    /// A screen committed a new phase (`screen` names it, `phase` the phase).
    static func phase(_ screen: String, _ phase: String) {
        #if DEBUG
        guard isOn else { return }
        record("phase \(screen) \(phase)")
        #endif
    }

    /// Anything else worth a line (how a tap opened a page).
    static func note(_ text: String) {
        #if DEBUG
        guard isOn else { return }
        record(text)
        #endif
    }

    /// A screen's toolbar changed its items after its content was shown: the button arrived on its own beat.
    static func toolbarLate(_ screen: String) {
        #if DEBUG
        guard isOn else { return }
        record("toolbarLate \(screen)")
        #endif
    }

    #if DEBUG
    private static let start = ContinuousClock.now

    private static func milliseconds(_ d: Duration) -> Int {
        Int(d.components.seconds * 1000 + d.components.attoseconds / 1_000_000_000_000_000)
    }

    private static func record(_ event: String) {
        FilmLog.note(event)
        guard let file else { return }
        let line = Data("t=\(milliseconds(start.duration(to: .now))) \(event)\n".utf8)
        if let handle = try? FileHandle(forWritingTo: file) {
            handle.seekToEndOfFile()
            handle.write(line)
            try? handle.close()
        } else {
            try? line.write(to: file)
        }
    }
    #endif
}
