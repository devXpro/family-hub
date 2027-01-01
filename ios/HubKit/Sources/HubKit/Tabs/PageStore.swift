import Foundation

/// The pages of one module's rows, in memory only («Screen = one frame»): a tap opens a page that is already here,
/// whole. Pages come from a batch read of the rows on screen (`prefetch`, hub `tab_pages_batch`), from a tap
/// (`load`), and from an action's answer (`keep`). Each copy keeps its rev, so reading it again costs no bytes when
/// nothing changed (`same`). Nothing is written to disk.
///
/// A read that began before a change here is the older word (`began` against `changes`): it never replaces the page an
/// action's answer carried, never brings back a page that is gone, and is kept only as stale after `markStale`. Nobody
/// waits for such a read instead of a new one.
@MainActor
public final class PageStore {
    public struct Key: Hashable, Sendable {
        public let section: String
        public let row: String

        public init(section: String, row: String) {
            self.section = section
            self.row = row
        }
    }

    public struct Entry: Sendable, Equatable {
        public var page: TabPage
        public var rev: String?
        public var fetchedAt: ContinuousClock.Instant
        /// The row as the list showed it when the page was read: a different row means the page may be old.
        public var fingerprint: Int?
        /// Read again before it is trusted (an action of the module, the app came back, the row changed).
        public var stale: Bool
    }

    /// What a read of one page gave.
    public enum Outcome: Sendable, Equatable {
        case page(Entry)
        case gone
    }

    /// The hub's reads, given by the app (through its connection helper).
    public struct Reader {
        /// `GET …/tab/page` with the rev held.
        public var single: (Key, String?) async throws -> Revised<TabPage>
        /// `GET …/tab/pages`; nil on a hub without it (no prefetch then: single reads would spend the read limit).
        public var batch: (([PageRequest]) async throws -> [PageEntry])?

        public init(single: @escaping (Key, String?) async throws -> Revised<TabPage>,
                    batch: (([PageRequest]) async throws -> [PageEntry])?) {
            self.single = single
            self.batch = batch
        }
    }

    /// A page older than this is read again when its row shows.
    public var maxAge: Duration = .seconds(60)
    public let capacity: Int
    private let reader: Reader
    private let now: () -> ContinuousClock.Instant

    private var entries: [Key: Entry] = [:]
    /// Most recently used last.
    private var recency: [Key] = []
    /// Changes so far: every `keep`, `drop`, `markStale` and `clear` is one. A read remembers the count it began at.
    private var changes = 0
    /// The change that last set or dropped a row's page, and the one that last cleared them all.
    private var changedAt: [Key: Int] = [:]
    private var clearedAt = 0
    private var singles: [Key: (began: Int, task: Task<Outcome, any Error>)] = [:]
    /// The batch on its way and the rows it reads.
    private var batch: (began: Int, task: Task<Void, Never>, keys: Set<Key>)?
    /// Rows asked for while a batch ran: read by the next one.
    private var waiting: [Key: Int?] = [:]
    /// A 429 answered: no batch before then.
    private var pausedUntil: ContinuousClock.Instant?

    public init(reader: Reader, capacity: Int = 300, now: @escaping () -> ContinuousClock.Instant = { .now }) {
        self.reader = reader
        self.capacity = capacity
        self.now = now
    }

    public var hasBatch: Bool { reader.batch != nil }

    /// The copy held for `key`, whatever its age.
    public func entry(_ key: Key) -> Entry? { entries[key] }

    /// A copy a tap may show at once: read since the last invalidation and under `maxAge`.
    public func isFresh(_ key: Key) -> Bool {
        guard let e = entries[key], !e.stale else { return false }
        return e.fetchedAt.duration(to: now()) < maxAge
    }

    /// A read of `key` is on its way (a tap's or a batch's).
    public func isLoading(_ key: Key) -> Bool { singles[key] != nil || batch?.keys.contains(key) == true }

    // MARK: Reads

    /// Reads `key` with the rev held (one read in flight per row: a second caller waits for the first; a batch that
    /// carries the row is waited for first).
    public func load(_ key: Key, fingerprint: Int? = nil) async throws -> Outcome {
        // One read per row: a second caller gets the same outcome (the read keeps its answer itself, before anyone
        // resumes).
        if let running = singles[key], running.began == changes { return try await running.task.value }
        if let batch, batch.began == changes, batch.keys.contains(key) {
            await batch.task.value
            if isFresh(key), let e = entries[key] { return .page(e) }
            if let running = singles[key], running.began == changes { return try await running.task.value }
        }
        let rev = entries[key]?.rev
        let began = changes
        let task = Task { [reader] in
            // A newer read of the row may have taken the place of this one.
            defer { if self.singles[key]?.began == began { self.singles[key] = nil } }
            do {
                return self.took(try await reader.single(key, rev), for: key, fingerprint: fingerprint, began: began)
            } catch let error as HubError where error.isGone {
                guard !self.isOlderWord(key, began: began) else { return self.held(key) }
                self.remove(key)
                return Outcome.gone
            }
        }
        singles[key] = (began, task)
        return try await task.value
    }

    /// A read that began at `began` came after the row's page was set or dropped here, or everything was cleared.
    private func isOlderWord(_ key: Key, began: Int) -> Bool {
        began < max(clearedAt, changedAt[key] ?? 0)
    }

    private func held(_ key: Key) -> Outcome { entries[key].map(Outcome.page) ?? .gone }

    /// A single read's answer, kept (as stale when `markStale` came after the read began).
    private func took(_ answer: Revised<TabPage>, for key: Key, fingerprint: Int?, began: Int) -> Outcome {
        guard !isOlderWord(key, began: began) else { return held(key) }
        switch answer {
        case .fresh(let page, let rev):
            let e = Entry(page: page, rev: rev, fetchedAt: now(), fingerprint: fingerprint, stale: began != changes)
            put(e, for: key)
            return .page(e)
        case .same:
            // The held copy is the page now.
            guard var e = entries[key] else { return .gone }
            e.fetchedAt = now()
            e.stale = began != changes
            if let fingerprint { e.fingerprint = fingerprint }
            put(e, for: key)
            return .page(e)
        }
    }

    /// Reads the pages of the rows on screen that are missing, old or changed, 20 a batch, one batch at a time. A hub
    /// without the batch route reads none ahead. `rows` holds each row's fingerprint.
    public func prefetch(_ rows: [(Key, Int)]) {
        guard reader.batch != nil else { return }
        for (key, fingerprint) in rows where needsRead(key, fingerprint: fingerprint) {
            waiting[key] = fingerprint
        }
        startBatch()
    }

    private func needsRead(_ key: Key, fingerprint: Int) -> Bool {
        if singles[key]?.began == changes { return false }
        if let batch, batch.began == changes, batch.keys.contains(key) { return false }
        guard let e = entries[key] else { return true }
        return e.fingerprint != fingerprint || !isFresh(key)
    }

    private func startBatch() {
        guard batch == nil, !waiting.isEmpty, let read = reader.batch else { return }
        if let pausedUntil, now() < pausedUntil { return }
        let chosen = Array(waiting.prefix(HubClient.batchRows))
        for (key, _) in chosen { waiting[key] = nil }
        let requests = chosen.map { PageRequest(section: $0.key.section, row: $0.key.row, rev: entries[$0.key]?.rev) }
        let fingerprints = Dictionary(uniqueKeysWithValues: chosen.map { ($0.key, $0.value) })
        let began = changes
        let task = Task { [weak self] in
            do {
                let answer = try await read(requests)
                self?.took(answer, fingerprints: fingerprints, began: began)
            } catch let error as HubError where error.code == .rateLimited {
                self?.pause(seconds: error.retryAfter ?? 5)
            } catch {}
            self?.batchEnded()
        }
        batch = (began, task, Set(fingerprints.keys))
    }

    private func batchEnded() {
        batch = nil
        startBatch()
    }

    private func pause(seconds: Int) {
        pausedUntil = now().advanced(by: .seconds(max(1, seconds)))
    }

    private func took(_ answer: [PageEntry], fingerprints: [Key: Int?], began: Int) {
        for entry in answer {
            let key = Key(section: entry.section, row: entry.row)
            guard let fingerprint = fingerprints[key], !isOlderWord(key, began: began) else { continue }
            switch entry.status {
            case .page(let page):
                put(Entry(page: page, rev: entry.rev, fetchedAt: now(), fingerprint: fingerprint, stale: began != changes),
                    for: key)
            case .same:
                guard var e = entries[key], e.rev == entry.rev else { continue }
                e.fetchedAt = now()
                e.stale = began != changes
                e.fingerprint = fingerprint
                put(e, for: key)
            case .gone:
                remove(key)
            case .error:
                // Kept as it was; the next list read tries again (no retry now: it would spend reads).
                break
            }
        }
    }

    // MARK: Changes

    /// A page an answer carried: newer than any read on its way.
    public func keep(_ page: TabPage, rev: String?, for key: Key, fingerprint: Int? = nil) {
        changes += 1
        changedAt[key] = changes
        put(Entry(page: page, rev: rev, fetchedAt: now(), fingerprint: fingerprint ?? entries[key]?.fingerprint,
                  stale: false), for: key)
    }

    private func put(_ entry: Entry, for key: Key) {
        entries[key] = entry
        recency.removeAll { $0 == key }
        recency.append(key)
        while recency.count > capacity {
            entries[recency.removeFirst()] = nil
        }
    }

    /// An answer said the row is gone: its page with it, and no read on its way brings it back.
    public func drop(_ key: Key) {
        changes += 1
        changedAt[key] = changes
        remove(key)
    }

    private func remove(_ key: Key) {
        entries[key] = nil
        recency.removeAll { $0 == key }
    }

    /// Everything is read again before a tap trusts it (an action of the module, the app came back). The copies stay
    /// as the base of the next read (a `same` costs no bytes).
    public func markStale() {
        changes += 1
        for key in entries.keys { entries[key]?.stale = true }
    }

    /// Forgets everything (the module is off, or refuses the person now); a read on its way keeps nothing either.
    public func clear() {
        changes += 1
        clearedAt = changes
        changedAt = [:]
        entries = [:]
        recency = []
        waiting = [:]
    }
}
