import Foundation
import SwiftUI

/// DEBUG: what a screen committed on its way to the person («Screen = one frame»): `FlickerUITests` reads it to fail
/// on a screen drawn piece by piece. With `-flickerProbe YES` the app counts per screen the phase changes, the
/// toolbar's late arrivals and how long each placeholder stayed, and shows the counts as the accessibility value of a
/// hidden element (`flicker.probe`). Release builds and launches without the argument record nothing.
@MainActor
enum FlickerProbe {
    #if DEBUG
    static let isOn = UserDefaults.standard.bool(forKey: "flickerProbe")
    /// What was recorded, in order: one line per event.
    private(set) static var lines: [String] = []
    /// Grows with every line, so the hidden element redraws.
    private(set) static var version = Observed()

    @Observable
    final class Observed {
        var count = 0
    }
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
        lines.append("t=\(milliseconds(start.duration(to: .now))) \(event)")
        version.count += 1
    }
    #endif
}

#if DEBUG
/// The probe's element: a 1 pt text in no colour whose label is every recorded line, joined by «; » («none» before the
/// first). Fully opaque, so the accessibility tree keeps it.
struct FlickerProbeView: View {
    var body: some View {
        if FlickerProbe.isOn {
            let _ = FlickerProbe.version.count
            Text(verbatim: ".")
                .font(.system(size: 1))
                .foregroundStyle(.clear)
                .frame(width: 1, height: 1)
                .allowsHitTesting(false)
                .accessibilityLabel(Text(verbatim: FlickerProbe.lines.isEmpty ? "none"
                                                   : FlickerProbe.lines.joined(separator: "; ")))
                .accessibilityIdentifier("flicker.probe")
        }
    }
}
#endif
