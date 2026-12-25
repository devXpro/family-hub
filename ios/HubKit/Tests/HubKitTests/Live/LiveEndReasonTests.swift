import Foundation
import Testing

@testable import HubKit

/// The module's `ended` reasons the viewers know (docs/CONTRACT.md "Messages"): only a known token maps to the app's
/// own text; any other reason, or none, is no reason, and the module's string is never shown.
@Suite("Live: the ended reasons")
struct LiveEndReasonTests {
    private func state(_ text: String) -> LiveModuleState? {
        if case .state(let s) = LiveMessage.decode(text: text) { s } else { nil }
    }

    @Test func idleIsTheOneKnownReason() {
        let s = state(#"{"t":"state","state":"ended","reason":"idle"}"#)
        #expect(s?.endReason == .idle)
    }

    @Test func anyOtherReasonOrNoneIsNoReason() {
        for reason in ["", "Idle", "idle ", "flood", "The assistant left"] {
            #expect(LiveModuleState(state: "ended", reason: reason).endReason == nil, "\(reason)")
        }
        #expect(state(#"{"t":"state","state":"ended"}"#)?.endReason == nil)
    }

    @Test func onlyEndedCarriesAReason() {
        for word in ["done", "live", "waiting", "surprise"] {
            #expect(LiveModuleState(state: word, reason: "idle").endReason == nil, "\(word)")
        }
    }
}
