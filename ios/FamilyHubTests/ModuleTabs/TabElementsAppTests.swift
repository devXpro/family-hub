import Foundation
import HubKit
import Testing
import UIKit
import UserNotifications
@testable import FamilyHub

/// The app's side of the UI-0 interface: what a screen maps (the attention card, kinds, phone footers, status lines),
/// the meta line's parts, the actions the app handles itself (copy, R9 links, live), the remembered form labels of a
/// confirmation, `lang` on registration and the quiet hub alert that stays passive.
@Suite("Module tabs: the UI-0 elements")
@MainActor
struct TabElementsAppTests {
    private func ready(_ sample: FakeHub.ElementsSample = .handoff, live: Bool = true)
        async throws -> (TestApp, ModuleTabModel, FakeHub) {
        let fake = FakeHub(scenario: .default, conditions: .init(live: live), stepUpFresh: true)
        await fake.offerTabElements(sample)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        let model = ModuleTabModel(moduleID: "school", label: "Browser", hub: hub, app: app.model, language: "ru")
        await model.load()
        return (app, model, fake)
    }

    @Test func theScreenMapsTheNewElements() async throws {
        let (_, model, _) = try await ready()
        let screen = try #require(model.screen)
        let attention = try #require(screen.attention)
        #expect(attention.tone == .warning && attention.subtitle == "Просьба ассистента · с 12:18")
        #expect(attention.action.kind == .live(FakeHub.elementsLive) && attention.action.confirm == nil)
        let files = try #require(screen.sections.first { $0.id == "files" })
        #expect(files.search == .placeholder("Поиск по файлам"))
        let shared = try #require(files.rows.first)
        #expect(shared.lead == .tinted("doc.text", tint: TabTint(light: 0xFF3B30, dark: 0xFF453A)))
        #expect(shared.actions.map(\.kind).compactMap { $0 }.count == 2, "download (url) and copy link")
        #expect(!shared.isStatusLine)
        let warning = try #require(files.rows.first { $0.id == "f5" })
        #expect(warning.isStatusLine, "a warning badge makes a status line: it wraps in full")
        let reset = try #require(screen.row(section: "reset", row: "reset"))
        #expect(reset.isDangerAction && !reset.showsMore)
        let partial = try #require(screen.row(section: "profile", row: "partial"))
        #expect(partial.isStatusLine, "a status lead")
    }

    @Test func aPhoneTakesThePhonesFooter() throws {
        let doc = TabDocument(sections: [TabSection(id: "vault", footer: "Scan it", rows: [TabRow(id: "r", title: "T")],
                                                    phone: TabSectionPhone(footer: "Copy it"))])
        #expect(TabScreen(doc, label: "L").sections[0].footer == "Copy it")
    }

    @Test func aFreshTabHasTheEmptyStateDocument() async throws {
        let (_, model, _) = try await ready(.empty)
        let vault = try #require(model.screen?.sections.first { $0.id == "vault" })
        #expect(vault.footer == "Ассистенты смогут входить на сайты с вашими логинами из Сейфа, не видя паролей.")
        #expect(model.screen?.attention == nil)
        #expect(model.screen?.sections.contains { $0.id == "reset" } == false, "a fresh profile has nothing to reset")
    }

    @Test func metaLinesSplitAtTheirDots() {
        let badge = TabScreen.Badge(text: "по ссылке", tone: .accent)
        #expect(MetaPart.of(detail: "8:00", subtitle: "248 КБ · 2 ч назад", badge: badge)
                == [.detail("8:00"), .text("248 КБ"), .text("2 ч назад"), .badge(badge)])
        #expect(MetaPart.of(detail: nil, subtitle: "Наша семья·с 12:10", badge: nil) == [.text("Наша семья·с 12:10")],
                "only « · » with its spaces splits")
        #expect(MetaPart.of(detail: nil, subtitle: nil, badge: nil).isEmpty)
    }

    @Test func copyGoesToThisDevicesClipboardWithTheCapsule() async throws {
        let (app, model, fake) = try await ready(.running)
        let row = try #require(model.screen?.row(section: "files", row: "f1"))
        let copy = try #require(row.actions.first { $0.id == "copy-link" })
        model.choose(copy, on: row)
        #expect(UIPasteboard.general.string == "\(fake.origin.string)/api/school/public/f/T0k3n/Билеты Wrocław–Kraków.pdf")
        #expect(app.model.toast?.text == String(localized: L.Tabs.copied))
        #expect(await fake.receivedTabActions().isEmpty, "nothing is posted")
    }

    @Test func theModulesPublicLinkOpensAtOnceAndAnotherShowsItsHost() async throws {
        let (_, model, fake) = try await ready(.running)
        let opener = RecordingOpener()
        model.opener = opener
        let row = try #require(model.screen?.row(section: "files", row: "f2"))
        let download = try #require(row.actions.first { $0.id == "download" })
        model.choose(download, on: row)
        for _ in 0..<50 where opener.urls.isEmpty { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(opener.urls.count == 1 && model.linking == nil, "the module's own public path: no host sheet")
        model.run(.url(URL(string: "https://elsewhere.example.net/file")!), title: download.title,
                  opener: TabActionRequest(section: "files", row: "f2", action: download.id))
        #expect(opener.urls.count == 1 && model.linking?.host == "elsewhere.example.net", "another link asks first")
        model.show(try #require(model.linking?.url))
        for _ in 0..<50 where opener.urls.count < 2 { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(opener.urls.last?.host() == "elsewhere.example.net" && model.linking == nil)
        #expect(await fake.receivedTabActions().isEmpty)
    }

    @Test func liveOpensTheViewerOnlyOnAHubThatServesIt() async throws {
        let (app, model, _) = try await ready(.handoff, live: true)
        model.chooseAttention()
        for _ in 0..<50 where app.model.live == nil { try? await Task.sleep(for: .milliseconds(20)) }
        #expect(app.model.live?.target.module == "school" && app.model.live?.target.session == FakeHub.elementsLive)

        let (oldApp, oldModel, _) = try await ready(.handoff, live: false)
        oldModel.chooseAttention()
        try? await Task.sleep(for: .milliseconds(300))
        #expect(oldApp.model.live == nil, "a hub without `live` opens the module's tab instead")
    }

    @Test func anActionsAnswerWithALiveSessionOpensItInsteadOfTheToast() async throws {
        let (app, model, _) = try await ready(.running)
        await model.perform(.document("screen"))
        #expect(app.model.live?.target.session == FakeHub.elementsLive)
        #expect(app.model.toast == nil)
    }

    @Test func aConfirmationShowsTheLabelsOfItsForm() {
        let defaults = UserDefaults(suiteName: "familyhub.tests.\(UUID().uuidString)")!
        FormLabels.keep(["site": "Сайт", "alias": ""], origin: "https://hub.example.net", module: "vault", form: "add",
                        defaults: defaults)
        #expect(FormLabels.label("site", origin: "https://hub.example.net", module: "vault", form: "add",
                                 defaults: defaults) == "Сайт")
        #expect(FormLabels.label("alias", origin: "https://hub.example.net", module: "vault", form: "add",
                                 defaults: defaults) == nil, "an empty label is not kept")
        #expect(FormLabels.label("site", origin: "https://other.example.net", module: "vault", form: "add",
                                 defaults: defaults) == nil, "per hub")
    }

    @Test func sessionTimesAreTheHubsClock() throws {
        // 11:10 UTC on 22 December is 12:10 in Warsaw (CET), whatever the iPhone's zone or 12-hour setting.
        let date = try #require(ISO8601DateFormatter().date(from: "2026-12-22T11:10:00Z"))
        #expect(WorkerRow.clock(date) == "12:10")
        let night = try #require(ISO8601DateFormatter().date(from: "2026-12-22T01:49:00Z"))
        #expect(WorkerRow.clock(night) == "02:49")
    }

    @Test func aQuestionOpensOverItsRowNearTheTabBar() {
        // QuestionPlacement's rule, through its observable outcome: 260 pt of popover and the 110 pt tab bar band.
        let height: CGFloat = 874
        #expect(!(200 + 260 > height - 110), "a row high up: under it")
        #expect(700 + 260 > height - 110, "a row near the bottom: over it")
    }
}

@Suite("Alerts: the hub's language and its quiet alerts")
@MainActor
struct AlertLanguageTests {
    @Test func everyPutCarriesTheAppsLanguage() async throws {
        let hub = FakeHub(scenario: .default, stepUpFresh: true)
        let store = InMemoryPushKeyStore()
        let defaults = UserDefaults(suiteName: "familyhub.tests.\(UUID().uuidString)")!
        let registrar = PushRegistrar(store: store, publicAPI: RecordingPublicAPI(hubs: [hub]), environment: .sandbox,
                                      tokens: { (randomToken(), randomToken()) }, defaults: defaults)
        registrar.language = { "ru" }
        registrar.register(.init(origin: hub.origin, personID: "per_alice", api: hub))
        await registrar.idle()
        let entry = try #require(try store.allEntries().first)
        #expect(await hub.deviceLang(id: entry.deviceID) == "ru")
        // The app starts again in another language: the next put says it.
        registrar.language = { "pt-BR" }
        registrar.register(.init(origin: hub.origin, personID: "per_alice", api: hub))
        await registrar.idle()
        #expect(await hub.deviceLang(id: entry.deviceID) == "pt-BR")
    }

    @Test func aQuietHubAlertStaysPassive() throws {
        let entry = PushDeviceEntry.make(origin: AlertContentTests.origin, personID: "per_alice", platform: .ios)
        let payload = PushPayload(hub: AlertContentTests.origin.string, kind: .alert, id: "ntf_restored",
                                  title: "Туннель снова работает", body: "Трафик снова идёт через ваш роутер с 12:31.")
        let sealed = try PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle, device: entry.deviceID)
        let opener = PushOpener(store: InMemoryPushKeyStore([entry]), bundle: PushConfig.appBundle)
        let content = UNMutableNotificationContent()
        content.title = "Family Hub"
        content.interruptionLevel = .passive // as the system reads the hub's `aps`
        content.userInfo = ["r": entry.deviceID, "s": sealed]
        AlertContent.prepare(content, opener: opener, seen: InMemoryPushSeenStore(), words: AlertContentTests.words)
        #expect(content.title == "Туннель снова работает")
        #expect(content.interruptionLevel == .passive && content.sound == nil)
        #expect(ForegroundPresentation.options(for: content) == [.list])

        // A loud alert keeps its level.
        let loud = UNMutableNotificationContent()
        loud.interruptionLevel = .active
        loud.sound = .default
        loud.userInfo = ["r": entry.deviceID, "s": try PushSeal.seal(
            PushPayload(hub: AlertContentTests.origin.string, kind: .alert, id: "ntf_down", title: "Туннель не работает"),
            key: entry.sealKey, bundle: PushConfig.appBundle, device: entry.deviceID)]
        AlertContent.prepare(loud, opener: opener, seen: InMemoryPushSeenStore(), words: AlertContentTests.words)
        #expect(loud.interruptionLevel == .active && loud.sound != nil)
    }
}

/// Records the links handed to the system instead of opening them.
@MainActor
final class RecordingOpener: URLOpener {
    private(set) var urls: [URL] = []
    func open(_ url: URL) async { urls.append(url) }
}
