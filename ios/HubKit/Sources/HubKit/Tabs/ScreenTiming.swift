import Foundation

/// When a screen shows a placeholder («Screen = one frame»): nothing for the first 150 ms of a read, and a placeholder
/// once shown stays at least 300 ms, so a read that lands in between never flashes it for a frame or two.
public enum ScreenTiming {
    /// A read shorter than this shows no placeholder at all.
    public static let threshold: Duration = .milliseconds(150)
    /// A placeholder, once shown, stays this long at least.
    public static let minimumVisible: Duration = .milliseconds(300)
    /// How long a push waits for its page before it goes with the page's still bars: the time a screen may be blank is
    /// spent before the page moves in.
    public static let pushHold: Duration = threshold

    /// How much longer a placeholder shown for `shownFor` stays before the content replaces it.
    public static func remainingHold(shownFor: Duration) -> Duration {
        shownFor >= minimumVisible ? .zero : minimumVisible - shownFor
    }
}
