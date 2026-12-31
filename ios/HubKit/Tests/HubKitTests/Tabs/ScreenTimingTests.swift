import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame»: a placeholder never flashes.
@Suite("Tabs: screen timing")
struct ScreenTimingTests {
    @Test func timingHoldsAPlaceholderForItsMinimum() {
        #expect(ScreenTiming.remainingHold(shownFor: .milliseconds(100)) == .milliseconds(200))
        #expect(ScreenTiming.remainingHold(shownFor: .milliseconds(300)) == .zero)
        #expect(ScreenTiming.remainingHold(shownFor: .seconds(2)) == .zero)
    }
}
