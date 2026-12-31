import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame», the contract (SPEC-API): revs and 304s, the batch route and the page in answers, on the
/// client (against a stub) and on the fake hub.
@Suite("Tabs: revisions, batch pages and the page in answers")
struct ScreenFramesTests {
    private static let page = #"{"version":1,"title":"example.com","subtitle":"www.example.com","blocks":[{"type":"facts","title":"Login","facts":[{"label":"User","value":"alice@example.com"}]}],"edit":{"id":"edit","title":"Edit","form":"edit"}}"#

    private func client(_ answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) throws
        -> (HubClient, RequestLog) {
        try PushTabsClientTests().client(answer: answer)
    }

    // MARK: Wire

    @Test func aRevComesFromStrongAndWeakTags() {
        #expect(Revision.from(etag: #""k3J9w2xQe1Lr0bTz8Yp4Aa""#) == "k3J9w2xQe1Lr0bTz8Yp4Aa")
        #expect(Revision.from(etag: #"W/"k3J9w2xQe1Lr0bTz8Yp4Aa""#) == "k3J9w2xQe1Lr0bTz8Yp4Aa")
        #expect(Revision.from(etag: nil) == nil)
        #expect(Revision.from(etag: #""""#) == nil)
        #expect(Revision.header("abc") == #""abc""#)
        #expect(Revision.isWellFormed("aB9_-") && !Revision.isWellFormed("a/b") && !Revision.isWellFormed(""))
    }

    @Test func discoveryNamesTheThreeKeys() throws {
        let old = try DiscoveryTests.doc()
        #expect(!old.tabETag && !old.tabPagesBatch && !old.tabActionPage)
        let new = try DiscoveryTests.doc(DiscoveryTests.native.replacingOccurrences(
            of: #""version": "1.5.0","#,
            with: #""version": "1.5.0", "tab_etag": true, "tab_pages_batch": true, "tab_action_page": true,"#))
        #expect(new.tabETag && new.tabPagesBatch && new.tabActionPage)
    }

    @Test func anActionAnswerCarriesThePageOrGone() throws {
        let d = HubJSON.decoder()
        let with = try d.decode(TabActionResult.self, from: Data("""
        {"document":\(PushTabsClientTests.document),"document_rev":"Dd","toast":"Done","page":\(Self.page),"page_rev":"Pr"}
        """.utf8))
        #expect(with.documentRev == "Dd" && with.page?.title == "example.com" && with.pageRev == "Pr" && !with.pageGone)
        let gone = try d.decode(TabActionResult.self, from: Data("""
        {"document":\(PushTabsClientTests.document),"page_gone":true}
        """.utf8))
        #expect(gone.pageGone && gone.page == nil)
        let old = try d.decode(TabActionResult.self, from: Data(#"{"toast":"Done","page_rev":"x"}"#.utf8))
        #expect(old.page == nil && old.pageRev == nil && !old.pageGone && old.documentRev == nil)
    }

    @Test func aPageReadSendsTheRevAndA304IsSame() async throws {
        let (c, log) = try client { r, _ in
            r.value(forHTTPHeaderField: "If-None-Match") == #""k3J9""#
                ? .answer(StubURLProtocol.Answer(status: 304, headers: ["ETag": #"W/"k3J9""#], body: Data()))
                : .answer(.json(200, Self.page, headers: ["ETag": #""k3J9""#]))
        }
        let first = try await c.tabPage(moduleID: "vault", language: "en", section: "logins", row: "l1", rev: nil)
        guard case .fresh(let page, let rev) = first else { Issue.record("not fresh"); return }
        #expect(page.title == "example.com" && rev == "k3J9")
        #expect(log.last?.0.value(forHTTPHeaderField: "If-None-Match") == nil)
        let second = try await c.tabPage(moduleID: "vault", language: "en", section: "logins", row: "l1", rev: "k3J9")
        #expect(second == .same(rev: "k3J9"))
        let (r, _) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "GET", "/api/account/modules/vault/tab/page", write: false)
        #expect(r.url?.query == "lang=en&section=logins&row=l1")
        #expect(r.cachePolicy == .reloadIgnoringLocalCacheData)
    }

    @Test func a304WithoutARevAskedForIsAnError() async throws {
        let (c, _) = try client { _, _ in .answer(StubURLProtocol.Answer(status: 304, headers: [:], body: Data())) }
        await #expect(throws: HubError.self) {
            _ = try await c.tab(moduleID: "vault", language: "en", rev: nil)
        }
    }

    @Test func theBatchSendsTheRowsInOrderAndReadsEachStatus() async throws {
        let (c, log) = try client { _, _ in
            .answer(.json(200, """
            {"pages":[{"section":"logins","row":"l1","status":"same","rev":"k3J9"},
              {"section":"logins","row":"l2","status":"page","rev":"Pq7","page":\(Self.page)},
              {"section":"logins","row":"l3","status":"gone"},
              {"section":"logins","row":"l4","status":"error","error":"upstream"}]}
            """))
        }
        let entries = try await c.tabPages(moduleID: "vault", language: "en", rows: [
            PageRequest(section: "logins", row: "l1", rev: "k3J9"), PageRequest(section: "logins", row: "l2"),
            PageRequest(section: "logins", row: "l3"), PageRequest(section: "logins", row: "l4"),
        ])
        #expect(entries.map(\.status) == [.same, .page(try HubJSON.decoder().decode(TabPage.self, from: Data(Self.page.utf8))),
                                          .gone, .error("upstream")])
        let (r, _) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "GET", "/api/account/modules/vault/tab/pages", write: false)
        #expect(r.url?.query == "lang=en&row=logins/l1/k3J9&row=logins/l2&row=logins/l3&row=logins/l4")
    }

    @Test func aBatchWhoseEntriesDoNotMatchIsABadAnswer() async throws {
        let (c, _) = try client { _, _ in .answer(.json(200, #"{"pages":[{"section":"s","row":"x","status":"gone"}]}"#)) }
        let err = await #expect(throws: HubError.self) {
            _ = try await c.tabPages(moduleID: "vault", language: "en", rows: [PageRequest(section: "s", row: "r")])
        }
        #expect(err?.code == .badAnswer)
        await #expect(throws: HubError.self) {
            _ = try await c.tabPages(moduleID: "vault", language: "en", rows: [])
        }
    }

    @Test func anActionAsksForThePageOnlyForARow() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, #"{"toast":"Done"}"#)) }
        _ = try await c.tabAction(moduleID: "vault", language: "en",
                                  TabActionRequest(section: "logins", row: "l2", action: "use_next"), page: true)
        #expect(log.last?.0.url?.query == "lang=en&page=1")
        _ = try await c.tabAction(moduleID: "vault", language: "en", .document("add"), page: true)
        #expect(log.last?.0.url?.query == "lang=en")
        _ = try await c.submitForm(moduleID: "vault", formID: "edit", language: "en",
                                   FormRequest(values: [:], opener: TabActionRequest(section: "logins", row: "l2",
                                                                                     action: "edit")), page: true)
        #expect(log.last?.0.url?.query == "lang=en&page=1")
    }

    // MARK: The fake hub

    private func fake(_ conditions: FakeHub.Conditions = .init()) async throws -> FakeHub {
        let hub = FakeHub(conditions: conditions)
        await hub.offerPeoplePages()
        return hub
    }

    @Test func theFakeAnswersSameForTheRevItGave() async throws {
        let hub = try await fake()
        guard case .fresh(_, let rev?) = try await hub.tabPage(moduleID: "school", language: "en", section: "today",
                                                               row: "t1", rev: nil) else {
            Issue.record("no rev"); return
        }
        #expect(rev.count == 22)
        let again = try await hub.tabPage(moduleID: "school", language: "en", section: "today", row: "t1", rev: rev)
        #expect(again == .same(rev: rev))
        guard case .fresh(_, let tabRev?) = try await hub.tab(moduleID: "school", language: "en", rev: nil) else {
            Issue.record("no tab rev"); return
        }
        #expect(try await hub.tab(moduleID: "school", language: "en", rev: tabRev) == .same(rev: tabRev))
        #expect(await hub.readLog() == ["page today/t1", "page today/t1", "tab", "tab"])
    }

    @Test func theFakesBatchMixesPageSameGoneAndError() async throws {
        let hub = try await fake()
        guard case .fresh(_, let rev?) = try await hub.tabPage(moduleID: "school", language: "en", section: "today",
                                                               row: "t1", rev: nil) else { return }
        await hub.failPages(["today/t2"])
        let entries = try await hub.tabPages(moduleID: "school", language: "en", rows: [
            PageRequest(section: "today", row: "t1", rev: rev), PageRequest(section: "today", row: "t2"),
            PageRequest(section: "today", row: "nope"), PageRequest(section: "later", row: "t4"),
        ])
        #expect(entries[0].status == .same && entries[0].rev == rev)
        #expect(entries[1].status == .error("upstream"))
        #expect(entries[2].status == .gone)
        if case .page = entries[3].status {} else { Issue.record("t4: \(entries[3].status)") }
        await hub.setFrames(batch: .rateLimited)
        let limited = await #expect(throws: HubError.self) {
            _ = try await hub.tabPages(moduleID: "school", language: "en", rows: [PageRequest(section: "today", row: "t1")])
        }
        #expect(limited?.code == .rateLimited && limited?.retryAfter == 2)
        await hub.setFrames(batch: .notFound)
        let missing = await #expect(throws: HubError.self) {
            _ = try await hub.tabPages(moduleID: "school", language: "en", rows: [PageRequest(section: "today", row: "t1")])
        }
        #expect(missing?.code == .notFound)
    }

    @Test func theFakesActionCarriesThePageGoneOrNothing() async throws {
        let hub = try await fake()
        let snooze = try await hub.tabAction(moduleID: "school", language: "en",
                                             TabActionRequest(section: "today", row: "t1", action: "snooze"), page: true)
        #expect(snooze.page != nil && snooze.pageRev?.count == 22 && snooze.documentRev?.count == 22)
        let done = try await hub.tabAction(moduleID: "school", language: "en",
                                           TabActionRequest(section: "today", row: "t1", action: "done"), page: true)
        #expect(done.pageGone && done.page == nil)
        await hub.setFrames(actionPage: false)
        let plain = try await hub.tabAction(moduleID: "school", language: "en",
                                            TabActionRequest(section: "today", row: "t2", action: "snooze"), page: true)
        #expect(plain.page == nil && !plain.pageGone && plain.documentRev != nil)
    }

    @Test func anOlderFakeHasNoneOfIt() async throws {
        let hub = try await fake(.init(screenFrames: false))
        guard case .document(let doc) = try await hub.discovery() else { Issue.record("no document"); return }
        #expect(!doc.tabETag && !doc.tabPagesBatch && !doc.tabActionPage)
        guard case .fresh(_, nil) = try await hub.tabPage(moduleID: "school", language: "en", section: "today",
                                                          row: "t1", rev: nil) else { Issue.record("a rev"); return }
        await #expect(throws: HubError.self) {
            _ = try await hub.tabPages(moduleID: "school", language: "en", rows: [PageRequest(section: "today", row: "t1")])
        }
        let result = try await hub.tabAction(moduleID: "school", language: "en",
                                             TabActionRequest(section: "today", row: "t1", action: "snooze"), page: true)
        #expect(result.page == nil && result.documentRev == nil)
    }
}
