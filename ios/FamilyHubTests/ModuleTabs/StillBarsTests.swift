import HubKit
import SwiftUI
import Testing
import UIKit
@testable import FamilyHub

/// «Screen = one frame»: the still bars take the very room of what comes after them. The screens are laid out in a window
/// of the test app, once as bars and once whole, and the places of their rows are compared.
@Suite("Module tabs: still bars in the place of the words", .serialized)
@MainActor
struct StillBarsTests {
    /// Rows of every kind: one line and two, a long title, people, a badge, a link, the «⋯», a footer, a fold.
    private static let document = TabDocument(sections: [
        TabSection(id: "today", title: "Today", footer: "They ring on every phone of the person they are for.", rows: [
            TabRow(id: "a", title: "Water the plants", subtitle: "every day · until Friday", detail: "21:05", emoji: "🪴",
                   badge: TabBadge(text: "call", tone: .accent), people: [TabPerson(id: "per_bob", name: "Bob", color: 1)]),
            TabRow(id: "b", title: "Buy tickets to the amusement park for the whole family before the sale ends", emoji: "🎟️"),
            TabRow(id: "c", title: "Take out the trash", detail: "20:57", emoji: "🗑️",
                   actions: [TabAction(id: "x", title: "Done"), TabAction(id: "y", title: "Later")]),
        ]),
        TabSection(id: "logins", title: "Logins", rows: (0..<6).map {
            TabRow(id: "l\($0)", title: "shop\($0).example.com", subtitle: "alice@example.com",
                   url: $0 == 1 ? "https://shop.example.com/" : nil, lead: .monogram("S"))
        }, preview: 2, search: .on),
        TabSection(id: "log", title: "Log", rows: [TabRow(id: "e", title: "Опубликован новый файл", lead: .symbol("done", tone: .success))]),
    ], actions: [TabAction(id: "add", title: "Add", form: "add", icon: "plus")])

    private func window(_ view: some View) async throws -> UIWindow {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = UIHostingController(rootView: view)
        window.isHidden = false
        window.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(700))
        window.layoutIfNeeded()
        return window
    }

    private func views<V: UIView>(_ type: V.Type, in view: UIView) -> [V] {
        view.subviews.flatMap { ((($0 as? V).map { [$0] }) ?? []) + views(type, in: $0) }
    }

    /// The top and height of everything a list shows, from its first row on.
    private func places(_ window: UIWindow) throws -> [String] {
        let list = try #require(views(UICollectionView.self, in: window).first)
        let frames = (list.visibleCells + list.visibleSupplementaryViews(ofKind: UICollectionView.elementKindSectionHeader)
            + list.visibleSupplementaryViews(ofKind: UICollectionView.elementKindSectionFooter))
            .map(\.frame).filter { $0.height > 0 }.sorted { ($0.minY, $0.height) < ($1.minY, $1.height) }
        let top = frames.first?.minY ?? 0
        return frames.map { "\(Int(($0.minY - top).rounded())) +\(Int($0.height.rounded()))" }
    }

    /// The tab's own document in the place of the sample module's.
    private func shown(_ document: TabDocument) async throws -> (TestApp, ActiveHub, ModuleTabItem) {
        let app = await TestApp.make([FakeHub(scenario: .default, stepUpFresh: true)])
        let hub = try #require(app.model.active)
        await app.settle()
        _ = hub.document(of: "school").keepAnswer(TabActionResult(document: document))
        let item = ModuleTabItem(id: "school", label: "Diary", symbol: "book")
        app.model.tab = .module("school")
        return (app, hub, item)
    }

    @Test func theTabsBarsAreWhereItsRowsWillBe() async throws {
        let (app, hub, item) = try await shown(Self.document)
        let whole = try await window(ModuleTabRoot(item: item).environment(hub).environment(app.model))
        let bars = try await window(NavigationStack {
            List { TabBars(shape: Self.document.shape) }.listStyle(.insetGrouped).navigationTitle(Text(verbatim: "Diary"))
        }.environment(hub).environment(app.model))
        let (real, still) = (try places(whole), try places(bars))
        #expect(real.count >= 8 && still == real)
    }

    @Test func aColdPagesBarsAreAsTallAsThePage() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        await fake.offerPeoplePages()
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        await app.settle()
        let list = ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model)
        await list.load(force: true)
        let route = RowPageRoute(section: "today", row: "t1")
        func page() -> some View { NavigationStack { RowPageView(route: route, list: list) }.environment(hub).environment(app.model) }
        let whole = try await window(page())
        let height = try #require(views(UIScrollView.self, in: whole).map(\.contentSize.height).max())
        list.pages.drop(PageStore.Key(section: "today", row: "t1"))
        await fake.setPageLatency(.seconds(4))
        let bars = try await window(page())
        let still = try #require(views(UIScrollView.self, in: bars).map(\.contentSize.height).max())
        #expect(height > 300 && abs(still - height) <= 1, "bars \(still), page \(height)")
    }
}
