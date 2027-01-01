import Foundation
@testable import HubKit
import Testing

/// «Screen = one frame»: the pages of a module's rows in memory, with their revs.
@MainActor
@Suite("Tabs: the page store")
struct PageStoreTests {
    typealias Key = PageStore.Key

    /// A reader on the fake hub's people-and-pages sample that counts what it was asked.
    final class Counter {
        var singles: [String] = []
        var batches: [[String]] = []
    }

    private func store(_ hub: FakeHub, batch: Bool = true, counter: Counter = Counter(),
                       now: @escaping () -> ContinuousClock.Instant = { .now }) -> PageStore {
        PageStore(reader: PageStore.Reader(single: { key, rev in
            counter.singles.append("\(key.row) \(rev == nil ? "-" : "rev")")
            return try await hub.tabPage(moduleID: "school", language: "en", section: key.section, row: key.row, rev: rev)
        }, batch: batch ? { rows in
            counter.batches.append(rows.map { "\($0.row) \($0.rev == nil ? "-" : "rev")" })
            return try await hub.tabPages(moduleID: "school", language: "en", rows: rows)
        } : nil), now: now)
    }

    private func hub() async -> FakeHub {
        let hub = FakeHub()
        await hub.offerPeoplePages()
        return hub
    }

    private func settle(_ store: PageStore) async {
        for _ in 0..<50 where store.isLoading(Key(section: "today", row: "t1")) || store.isLoading(Key(section: "today", row: "t2")) {
            try? await Task.sleep(for: .milliseconds(5))
        }
    }

    @Test func aLoadKeepsThePageAndASecondLoadSendsItsRev() async throws {
        let counter = Counter()
        let s = store(await hub(), counter: counter)
        let key = Key(section: "today", row: "t1")
        guard case .page(let first) = try await s.load(key) else { Issue.record("gone"); return }
        #expect(first.rev != nil && s.isFresh(key))
        guard case .page(let second) = try await s.load(key) else { Issue.record("gone"); return }
        #expect(second.page == first.page)
        #expect(counter.singles == ["t1 -", "t1 rev"])
    }

    @Test func aGoneRowIsDropped() async throws {
        let s = store(await hub())
        let key = Key(section: "today", row: "nope")
        #expect(try await s.load(key) == .gone)
        #expect(s.entry(key) == nil)
    }

    @Test func prefetchReadsTheRowsOnScreenInOneBatchAndOnlyWhatIsMissing() async throws {
        let counter = Counter()
        let s = store(await hub(), counter: counter)
        let t1 = Key(section: "today", row: "t1"), t2 = Key(section: "today", row: "t2")
        s.prefetch([(t1, 1), (t2, 2)])
        #expect(s.isLoading(t1) && s.isLoading(t2))
        await settle(s)
        #expect(s.isFresh(t1) && s.isFresh(t2))
        #expect(counter.batches.count == 1 && Set(counter.batches[0]) == ["t1 -", "t2 -"])
        // Fresh and the same row: nothing to read.
        s.prefetch([(t1, 1), (t2, 2)])
        #expect(counter.batches.count == 1)
        // The row changed: read again, with the rev held.
        s.prefetch([(t1, 9), (t2, 2)])
        await settle(s)
        #expect(counter.batches.count == 2 && counter.batches[1] == ["t1 rev"])
        #expect(s.entry(t1)?.fingerprint == 9)
    }

    @Test func aTapWaitsForTheBatchThatCarriesItsRow() async throws {
        let counter = Counter()
        let s = store(await hub(), counter: counter)
        let t1 = Key(section: "today", row: "t1")
        s.prefetch([(t1, 1)])
        guard case .page = try await s.load(t1) else { Issue.record("gone"); return }
        #expect(counter.singles.isEmpty && counter.batches.count == 1)
    }

    @Test func staleCopiesAreReadAgainAndOldOnesToo() async throws {
        var clock = ContinuousClock.now
        let counter = Counter()
        let s = store(await hub(), counter: counter, now: { clock })
        let t1 = Key(section: "today", row: "t1")
        s.prefetch([(t1, 1)])
        await settle(s)
        s.markStale()
        #expect(!s.isFresh(t1) && s.entry(t1) != nil)
        s.prefetch([(t1, 1)])
        await settle(s)
        #expect(s.isFresh(t1) && counter.batches.count == 2 && counter.batches[1] == ["t1 rev"])
        clock = clock.advanced(by: .seconds(61))
        #expect(!s.isFresh(t1))
    }

    @Test func aHubWithoutTheBatchReadsNothingAhead() async throws {
        let counter = Counter()
        let s = store(await hub(), batch: false, counter: counter)
        s.prefetch([(Key(section: "today", row: "t1"), 1)])
        #expect(!s.isLoading(Key(section: "today", row: "t1")) && counter.singles.isEmpty)
    }

    @Test func a429PausesTheBatches() async throws {
        let hub = await hub()
        await hub.setFrames(batch: .rateLimited)
        let counter = Counter()
        let s = store(hub, counter: counter)
        let t1 = Key(section: "today", row: "t1")
        s.prefetch([(t1, 1)])
        await settle(s)
        s.prefetch([(t1, 1)])
        #expect(counter.batches.count == 1 && !s.isLoading(t1))
    }

    @Test func theStoreKeepsAtMostItsCapacity() {
        let s = PageStore(reader: PageStore.Reader(single: { _, _ in throw HubError.offline }, batch: nil), capacity: 2)
        for row in ["a", "b", "c"] { s.keep(TabPage(title: row), rev: nil, for: Key(section: "s", row: row)) }
        #expect(s.entry(Key(section: "s", row: "a")) == nil && s.entry(Key(section: "s", row: "c")) != nil)
    }

    // MARK: A read that began before a change here is the older word

    @MainActor private final class Gate {
        var isOpen = false
        func wait() async { while !isOpen { try? await Task.sleep(for: .milliseconds(1)) } }
    }

    /// A store whose first read (a batch, or a single one) waits for `gate` and then answers the page as it was before;
    /// every later read answers `now`.
    private func lateStore(_ gate: Gate, single: Bool, before: PageEntry.Status? = nil) -> (PageStore, Counter) {
        let counter = Counter()
        let old = TabPage(title: "before"), new = TabPage(title: "now")
        return (PageStore(reader: PageStore.Reader(single: { key, _ in
            counter.singles.append(key.row)
            guard single, counter.singles.count == 1 else { return .fresh(new, rev: "r3") }
            await gate.wait()
            return .fresh(old, rev: "r1")
        }, batch: single ? nil : { rows in
            counter.batches.append(rows.map(\.row))
            let first = counter.batches.count == 1
            if first { await gate.wait() }
            return rows.map { PageEntry(section: $0.section, row: $0.row, rev: first ? "r1" : "r3",
                                        status: first ? before ?? .page(old) : .page(new)) }
        })), counter)
    }

    private func drain(_ s: PageStore, _ key: Key) async {
        for _ in 0..<400 where s.isLoading(key) { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(!s.isLoading(key))
    }

    @Test func aBatchThatBeganBeforeAnActionNeverReplacesItsPage() async {
        for before: PageEntry.Status in [.page(TabPage(title: "before")), .same, .gone] {
            let gate = Gate(), key = Key(section: "s", row: "r")
            let (s, _) = lateStore(gate, single: false, before: before)
            s.prefetch([(key, 1)])
            s.markStale()
            s.keep(TabPage(title: "after"), rev: "r2", for: key)
            gate.isOpen = true
            await drain(s, key)
            #expect(s.entry(key)?.page.title == "after" && s.entry(key)?.rev == "r2" && s.isFresh(key))
        }
    }

    @Test func aTapsReadThatBeganBeforeAnActionNeverReplacesItsPage() async throws {
        let gate = Gate(), key = Key(section: "s", row: "r")
        let (s, _) = lateStore(gate, single: true)
        let read = Task { try await s.load(key) }
        while !s.isLoading(key) { await Task.yield() }
        s.markStale()
        s.keep(TabPage(title: "after"), rev: "r2", for: key)
        gate.isOpen = true
        guard case .page(let shown) = try await read.value else { Issue.record("gone"); return }
        #expect(shown.page.title == "after", "whoever waited gets the newer page")
        #expect(s.entry(key)?.page.title == "after" && s.isFresh(key))
    }

    @Test func aGonePageStaysGone() async throws {
        let gate = Gate(), key = Key(section: "s", row: "r")
        let (batched, _) = lateStore(gate, single: false)
        batched.prefetch([(key, 1)])
        batched.markStale()
        batched.drop(key)
        let (tapped, _) = lateStore(gate, single: true)
        let read = Task { try await tapped.load(key) }
        while !tapped.isLoading(key) { await Task.yield() }
        tapped.drop(key)
        gate.isOpen = true
        await drain(batched, key)
        #expect(batched.entry(key) == nil)
        #expect(try await read.value == .gone)
        #expect(tapped.entry(key) == nil)
    }

    @Test func aReadFromBeforeAnInvalidationIsKeptAsStaleAndReadAgain() async {
        let gate = Gate(), key = Key(section: "s", row: "r")
        let (s, counter) = lateStore(gate, single: false)
        s.prefetch([(key, 1)])
        s.markStale()
        s.prefetch([(key, 1)])
        gate.isOpen = true
        await drain(s, key)
        #expect(counter.batches.count == 2, "the row waits for a batch of its own")
        #expect(s.entry(key)?.page.title == "now" && s.isFresh(key))
    }

    @Test func aTapAfterAnInvalidationDoesNotWaitForTheOlderRead() async throws {
        let gate = Gate(), key = Key(section: "s", row: "r")
        let (s, counter) = lateStore(gate, single: true)
        let old = Task { try await s.load(key) }
        while !s.isLoading(key) { await Task.yield() }
        s.markStale()
        guard case .page(let shown) = try await s.load(key) else { Issue.record("gone"); return }
        #expect(shown.page.title == "now" && counter.singles.count == 2)
        gate.isOpen = true
        _ = try await old.value
        #expect(!s.isLoading(key))
    }

    @Test func nothingReadBeforeAClearIsKept() async {
        let gate = Gate(), key = Key(section: "s", row: "r")
        let (s, _) = lateStore(gate, single: false)
        s.prefetch([(key, 1)])
        s.clear()
        gate.isOpen = true
        await drain(s, key)
        #expect(s.entry(key) == nil)
    }

    @Test func twoCallersOfOneReadBothGetThePage() async throws {
        let hub = await hub()
        await hub.setPageLatency(.milliseconds(50))
        let counter = Counter()
        let s = store(hub, counter: counter)
        let key = Key(section: "today", row: "t1")
        async let first = s.load(key)
        try await Task.sleep(for: .milliseconds(10))
        let second = try await s.load(key)
        guard case .page = try await first, case .page = second else { Issue.record("gone"); return }
        #expect(counter.singles.count == 1, "one read for both")
    }
}
