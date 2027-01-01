import Foundation
import HubKit
import SwiftUI
import Testing
import UIKit
@testable import FamilyHub

/// «Screen = one frame» before the tabs: the page stays behind the hub's sheet, and nothing that comes later (a note, a
/// spinner) moves what is on it.
@MainActor
@Suite("Onboarding: one frame")
struct OnboardingOneFrameTests {
    /// A sheet that looks at the app while it is open, then closes.
    private final class PeekingSheet: WebSheet {
        var look: @MainActor () -> Void = {}
        func open(_ url: URL, callbackScheme: String) async throws(WebSheetError) -> URL {
            look()
            throw .closed
        }
    }

    /// «Продолжить» spins on the page that asked; the page does not turn into a check again.
    @Test func theAddressCheckStaysBehindTheSheet() async throws {
        let fake = FakeHub(conditions: .init(appConnect: true), stepUpFresh: true, origin: TestOrigins.main)
        let url = try await fake.makeLink(.member)
        let sheet = PeekingSheet()
        let app = await TestApp.make([fake], seeded: false, webSheet: sheet)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let flow = try #require(app.model.currentOnboarding?.steps.compactMap(\.linkFlow).last)
        var seen: (LinkFlow.Phase, Bool)?
        sheet.look = { seen = (flow.phase, flow.busy) }
        await flow.confirmHub()
        #expect(seen?.0 == .confirmHub && seen?.1 == true)
        #expect(!flow.busy)
    }

    /// «Open services»: the tabs take the screen from the last page, and the welcome does not pass by.
    @Test func theLastPageStaysUntilTheTabs() async throws {
        let fake = FakeHub(stepUpFresh: true, origin: TestOrigins.main)
        let url = try await fake.makeLink(.member)
        let app = await TestApp.make([fake], seeded: false)
        app.model.open(try HubLink(parsing: url, appScheme: "familyhub"), pastedChangeCount: nil)
        await app.model.linkTask?.value
        let root = try #require(app.model.rootOnboarding)
        let flow = try #require(root.steps.compactMap(\.linkFlow).last)
        await flow.debugShow(.done)
        #expect(flow.step == .done)
        await flow.finish()
        #expect(app.model.rootOnboarding == nil && app.model.tab == .services)
        #expect(root.path.last?.linkFlow === flow, "not popped on its way out")
    }

    /// Where the page's text is, in a window of an iPhone's size.
    private func top(of page: some View) throws -> CGFloat {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: 393, height: 852)
        let host = UIHostingController(rootView: page)
        window.rootViewController = host
        window.isHidden = false
        window.layoutIfNeeded()
        func find(_ view: UIView) -> UIView? {
            view is Marker ? view : view.subviews.lazy.compactMap(find).first
        }
        defer { window.isHidden = true }
        return find(host.view).map { $0.convert($0.bounds, to: window).minY } ?? -1
    }

    private final class Marker: UIView {}
    private struct MarkerView: UIViewRepresentable {
        func makeUIView(context: Context) -> Marker { Marker() }
        func updateUIView(_ view: Marker, context: Context) {}
    }

    private func page(note: LocalizedStringResource?, busy: Bool = false) -> some View {
        OnboardingPage(note: note.map { OnboardingNote(text: $0) }) {
            MarkerView().frame(height: 120)
        } buttons: {
            PrimaryButton(title: L.retry, busy: busy) {}
        }
    }

    @Test func aNoteAndASpinnerMoveNothing() throws {
        let still = try top(of: page(note: nil))
        #expect(still > 100)
        #expect(try abs(top(of: page(note: L.offlineText)) - still) < 0.5)
        #expect(try abs(top(of: page(note: nil, busy: true)) - still) < 0.5)
    }

    /// A busy button is as wide and as tall as it was.
    @Test(arguments: [nil, "faceid"])
    func aBusyButtonKeepsItsSize(symbol: String?) {
        func size(_ busy: Bool) -> CGSize {
            UIHostingController(rootView: PrimaryButton(title: L.retry, symbol: symbol, busy: busy) {}.fixedSize())
                .sizeThatFits(in: CGSize(width: 393, height: 852))
        }
        #expect(size(true) == size(false))
    }

    /// The schedule's own retries show nothing: the banner is the same picture with and without one.
    @Test func theBannersRetryIsQuietByItself() {
        func picture(_ retrying: Bool) -> Data? {
            let view = ConnectionBanner(problem: .hubUnreachable, isRetrying: retrying, retry: {})
                .frame(width: 360, height: 48)
            return ImageRenderer(content: view).uiImage?.pngData()
        }
        #expect(picture(false) != nil && picture(true) == picture(false))
    }

    /// The watch's line about notifications is known before the system is asked.
    @Test func theWatchKeepsItsLastAnswerAboutNotifications() throws {
        let defaults = try #require(UserDefaults(suiteName: "familyhub.tests.\(UUID().uuidString)"))
        #expect(!WatchCalls.alertsOff(in: defaults))
        WatchCalls.save(alertsOff: true, in: defaults)
        #expect(WatchCalls.alertsOff(in: defaults))
    }
}
