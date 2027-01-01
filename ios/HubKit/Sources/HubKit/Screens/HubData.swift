import Foundation
import Observation

/// Everything the app knows of one hub for one person, in one place. Screens draw from it (`data[.account]`) and ask it to
/// read (`refresh(.services)`); it asks the hub.
///
/// - **A read of a screen changes it once.** All its needs are asked together, those that come out of an answer after it,
///   and the answers are shown in one turn of the main actor: one frame.
/// - **One answer, one place.** Two screens that need the same answer share the read on its way and show the same value.
/// - **An older word never wins.** An answer asked for before the person changed something here (`change`), or before the
///   answer on show was asked for, is dropped.
/// - **A failure changes nothing that is shown**, except for reads that say so (`HubRead.forgets`).
///
/// The first value of an answer is the snapshot's (`HubRead.restore`), so the first frame of a launch is whole too.
@MainActor
public final class HubData {
    /// What `HubData` needs of the app.
    public struct Host {
        /// Runs a call against the hub with the app's rules (the session, the connection banner). The flag: a session that
        /// ended may ask the person to sign in again. Throws `CancellationError` when the answer belongs to nobody any
        /// more.
        public var call: @MainActor (Bool, @escaping @Sendable (any HubAPI) async throws -> any Sendable) async throws
            -> any Sendable
        /// The hub's discovery document: what the hub offers.
        public var document: @MainActor () -> DiscoveryDocument?
        /// The snapshot the launch began with.
        public var snapshot: @MainActor () -> HubSnapshot?
        /// Keeps an answer in the snapshot.
        public var keep: @MainActor ((inout HubSnapshot) -> Void) -> Void
        /// Shows a change: the app decides whether it is animated. Must run the closure before it returns.
        public var show: @MainActor (Change, () -> Void) -> Void
        /// Told after a change was shown, in the same turn (the tab bar follows the account).
        public var changed: @MainActor (Set<String>) -> Void

        public init(call: @escaping @MainActor (Bool, @escaping @Sendable (any HubAPI) async throws -> any Sendable)
                        async throws -> any Sendable,
                    document: @escaping @MainActor () -> DiscoveryDocument? = { nil },
                    snapshot: @escaping @MainActor () -> HubSnapshot? = { nil },
                    keep: @escaping @MainActor ((inout HubSnapshot) -> Void) -> Void = { _ in },
                    show: @escaping @MainActor (Change, () -> Void) -> Void = { _, apply in apply() },
                    changed: @escaping @MainActor (Set<String>) -> Void = { _ in }) {
            self.call = call
            self.document = document
            self.snapshot = snapshot
            self.keep = keep
            self.show = show
            self.changed = changed
        }
    }

    /// One change of what the screens draw.
    public struct Change: Sendable, Equatable {
        /// The screen whose read brought it; "" for the person's own change.
        public let screen: String
        public let keys: Set<String>
        /// The screen was not whole before it: this is its first frame.
        public let isFirst: Bool
        /// Nothing but numbers that move by themselves (`HubRead.inPlace`).
        public var inPlace = false
        /// The person did it here (`set`, `change`).
        public var isOwn: Bool { screen.isEmpty }
    }

    /// What is known of one answer.
    enum Content: Sendable {
        /// Not asked yet, or not answered.
        case unread
        case value(any Sendable)
        /// The hub has none of it.
        case none
        /// It takes longer than a screen waits for it: drawn without it until it is there.
        case late
        /// Nothing to show and the read failed.
        case failed(any Error)

        /// A screen that needs it can be drawn.
        var isSettled: Bool { if case .unread = self { false } else { true } }
        /// The hub said what it is: a failure later does not take it away.
        var isAnswer: Bool {
            switch self {
            case .value, .none: true
            case .unread, .late, .failed: false
            }
        }
    }

    /// The answer of one read and when it was asked for.
    struct Outcome: Sendable {
        enum Result: Sendable {
            case answer(Content)
            case failure(any Error)
            /// Longer than the screen waits.
            case late
            /// It belongs to nobody any more (signed out, another hub).
            case dropped
        }

        let asked: ContinuousClock.Instant
        let result: Result
    }

    @Observable
    @MainActor
    final class Slot {
        /// What it is an answer to.
        @ObservationIgnored let read: AnyHubRead
        var content: Content
        /// When the answer shown was asked for, or when the person changed it here; nil for the snapshot's.
        @ObservationIgnored var asOf: ContinuousClock.Instant?
        /// The read on its way, and whether it may ask the person to sign in again.
        @ObservationIgnored var running: (asked: ContinuousClock.Instant, asks: Bool, task: Task<Outcome, Never>)?

        init(_ content: Content, of read: AnyHubRead) {
            self.content = content
            self.read = read
        }
    }

    /// The answers of a refresh before they are shown.
    @MainActor
    final class Draft {
        private(set) var outcomes: [String: (read: AnyHubRead, outcome: Outcome)] = [:]

        /// An answer; that of a read made out of another one is the other one's too.
        func take(_ outcome: Outcome, of read: AnyHubRead) {
            guard let source = read.source?(), let reduce = read.reduce else {
                outcomes[read.key] = (read, outcome)
                return
            }
            outcomes[source.key] = (source, outcome)
            var own = outcome
            if case .answer(.value(let value)) = outcome.result {
                own = Outcome(asked: outcome.asked, result: .answer(reduce(value).map(Content.value) ?? .none))
            }
            outcomes[read.key] = (read, own)
        }
    }

    /// What is known while the needs of a screen are named: the answers that just came, else what is shown.
    @MainActor
    public struct Known {
        let data: HubData
        let draft: Draft?

        /// The value; nil when there is none (yet).
        public subscript<Value>(_ read: HubRead<Value>) -> Value? {
            if case .value(let value) = content(read.key) ?? data.slot(read.erased).content { return value as? Value }
            return nil
        }

        /// The read failed and there is nothing to show of it.
        public func failed<Value>(_ read: HubRead<Value>) -> Bool {
            if case .failed = content(read.key) ?? data.slot(read.erased).content { return true }
            return false
        }

        /// What the hub offers.
        public var document: DiscoveryDocument? { data.host.document() }

        private func content(_ key: String) -> Content? {
            guard let outcome = draft?.outcomes[key]?.outcome else { return nil }
            switch outcome.result {
            case .answer(let content): return content
            // A failure leaves what is shown; with nothing shown it is the answer.
            case .failure(let error): return data.slots[key].map { $0.content.isAnswer ? $0.content : .failed(error) }
            case .late, .dropped: return nil
            }
        }
    }

    /// Collects what a screen names: `need(.connections)`, and `need.main(.account)` for what the screen is nothing
    /// without (when that fails and nothing of it is known, the screen is its error).
    @MainActor
    public final class Needs {
        fileprivate(set) var reads: [AnyHubRead] = []
        fileprivate(set) var mains: Set<String> = []
        private var named: Set<String> = []

        public func callAsFunction<Value>(_ read: HubRead<Value>) {
            guard named.insert(read.key).inserted else { return }
            reads.append(read.erased)
        }

        public func main<Value>(_ read: HubRead<Value>) {
            self(read)
            mains.insert(read.key)
        }
    }

    private let host: Host
    private let now: @MainActor () -> ContinuousClock.Instant
    private var slots: [String: Slot] = [:]
    /// The screens with nothing to draw that are being read, and since when.
    private var waiting: [String: ContinuousClock.Instant] = [:]
    /// The screens in front of the person, or about to be.
    private var shown: [Screen] = []
    /// Whose answers these are: grows with `reset`. What a read that began before it brings belongs to somebody else.
    private var epoch = 0

    public init(host: Host, now: @escaping @MainActor () -> ContinuousClock.Instant = { .now }) {
        self.host = host
        self.now = now
    }

    // MARK: What is known

    /// The value shown; nil when there is none (yet). A view that reads it is drawn again when it changes.
    public subscript<Value>(_ read: HubRead<Value>) -> Value? {
        if case .value(let value) = slot(read.erased).content { return value as? Value }
        return nil
    }

    /// It is known what there is to show of it, if anything.
    public func isSettled<Value>(_ read: HubRead<Value>) -> Bool { slot(read.erased).content.isSettled }

    /// The hub answered: a value, or that it has none.
    public func isAnswered<Value>(_ read: HubRead<Value>) -> Bool { slot(read.erased).content.isAnswer }

    /// Why there is nothing to show of it; nil while there is, or while it is on its way.
    public func failure<Value>(_ read: HubRead<Value>) -> (any Error)? {
        if case .failed(let error) = slot(read.erased).content { return error }
        return nil
    }

    /// Everything the screen draws is known: it can be drawn whole.
    public func isWhole(_ screen: Screen) -> Bool {
        needs(of: screen, draft: nil).reads.allSatisfy { slot($0).content.isSettled }
    }

    /// When the read began that a screen with nothing to draw waits for; nil when none does.
    public func waitingSince(_ screen: Screen) -> ContinuousClock.Instant? { waiting[screen.name] }

    /// Reads a screen that is not whole and waits for it, at most `limit` (the read goes on).
    public func wait(for screen: Screen, atMost limit: Duration) async {
        guard !isWhole(screen) else { return }
        let read = Task { _ = await refresh(screen) }
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            let once = Once<Void>(continuation)
            Task {
                await read.value
                once.resume(())
            }
            Task {
                try? await Task.sleep(for: limit)
                once.resume(())
            }
        }
    }

    /// Why the screen has nothing to draw: one of its main needs failed and nothing of it is known.
    public func failure(of screen: Screen) -> (any Error)? {
        let needs = needs(of: screen, draft: nil)
        for read in needs.reads where needs.mains.contains(read.key) {
            if case .failed(let error) = slot(read).content { return error }
        }
        return nil
    }

    /// The keys of everything the screen draws, as far as it is known.
    func keys(of screen: Screen) -> Set<String> { Set(needs(of: screen, draft: nil).reads.map(\.key)) }

    /// A screen is in front of the person now (or about to be), or not any more. What another screen's read changes of it
    /// comes with everything it needs then.
    public func shows(_ screen: Screen, _ on: Bool) {
        if on {
            shown.append(screen)
        } else if let i = shown.firstIndex(of: screen) {
            shown.remove(at: i)
        }
    }

    /// Something of `keys` is in front of the person.
    public func isShown(_ keys: Set<String>) -> Bool { shown.contains { !self.keys(of: $0).isDisjoint(with: keys) } }

    private func needs(of screen: Screen, draft: Draft?) -> Needs {
        let needs = Needs()
        screen.needs(Known(data: self, draft: draft), needs)
        return needs
    }

    private func slot(_ read: AnyHubRead) -> Slot {
        if let slot = slots[read.key] { return slot }
        var content = Content.unread
        if let snapshot = host.snapshot(), let restore = read.restore {
            if let value = restore(snapshot) {
                content = .value(value)
            } else if snapshot.none?.contains(read.key) == true {
                content = .none
            }
        }
        let slot = Slot(content, of: read)
        slots[read.key] = slot
        return slot
    }

    // MARK: Reading

    /// Reads everything the screen draws and shows it in one change. Answers asked for less than `maxAge` ago are not
    /// asked for again (`.zero`: every one is, also those the hub had none of). Returns the errors of reads whose older
    /// answers stay on show.
    ///
    /// - It goes on when the caller is cancelled (the person left the screen): what it reads is there the next time.
    /// - An answer that takes longer than its `patience` does not hold the others back. It is shown when it comes, in one
    ///   more change.
    ///
    /// - Parameter asks: a session that ended may ask the person to sign in again (Face ID). Off for what the app reads
    ///   ahead by itself.
    @discardableResult
    public func refresh(_ screen: Screen, maxAge: Duration = .seconds(10), asks: Bool = true) async -> [any Error] {
        let order = Order(notBefore: now().advanced(by: .zero - maxAge), again: maxAge <= .zero, asks: asks, epoch: epoch)
        if !isWhole(screen), waiting[screen.name] == nil { waiting[screen.name] = now() }
        var errors: [any Error] = []
        var late: [Late] = []
        var asked: Set<String> = []
        repeat {
            let draft = Draft()
            late += await fill(draft, for: screen, order, but: asked, waits: false)
            guard order.epoch == epoch else { return [] }
            errors += commit(draft, for: screen)
            asked.formUnion(draft.outcomes.keys)
            // Another screen's read brought a newer answer meanwhile, and this screen needs more with it.
        } while needs(of: screen, draft: nil).reads.contains { !slot($0).content.isSettled && !asked.contains($0.key) }
        waiting[screen.name] = nil
        if !late.isEmpty { Task { await take(late, for: screen, order) } }
        return errors
    }

    /// What a refresh asks for, and for whom.
    private struct Order {
        /// Answers asked for before it are asked for again.
        let notBefore: ContinuousClock.Instant
        /// "The hub has none" too, whatever its age: the person pulled, or something was changed.
        let again: Bool
        let asks: Bool
        let epoch: Int
    }

    /// A read that took longer than the screen waits for it.
    private typealias Late = (read: AnyHubRead, answer: Task<Outcome, Never>)

    /// Asks for everything the screen needs and has no recent answer to, and for what those answers need, until nothing
    /// new is named. Returns the reads that are late.
    private func fill(_ draft: Draft, for screen: Screen, _ order: Order, but asked: Set<String> = [], waits: Bool) async
        -> [Late] {
        var late: [Late] = []
        while order.epoch == epoch {
            var wanted = needs(of: screen, draft: draft).reads.filter { read in
                draft.outcomes[read.key] == nil && !asked.contains(read.key) && !isFresh(read, order)
            }
            // A screen on show that is whole stays whole: what these answers add to it is read before they are shown.
            for other in shown where other != screen && isWhole(other) {
                wanted += needs(of: other, draft: draft).reads.filter { read in
                    draft.outcomes[read.key] == nil && !asked.contains(read.key) && !slot(read).content.isSettled
                        && !wanted.contains { $0.key == read.key }
                }
            }
            guard !wanted.isEmpty else { break }
            let running = wanted.map { read in
                let (asked, answer) = start(read, order)
                let limit = waits ? nil : read.patience
                return (read, answer, Task { () -> Outcome in
                    guard let limit else { return await answer.value }
                    return await Self.first(of: answer, within: limit) ?? Outcome(asked: asked, result: .late)
                })
            }
            for (read, answer, outcome) in running {
                let outcome = await outcome.value
                if case .late = outcome.result { late.append((read, answer)) }
                draft.take(outcome, of: read)
            }
        }
        return late
    }

    /// Shows the late answers of a refresh once all of them are there, with what follows from them.
    private func take(_ late: [Late], for screen: Screen, _ order: Order) async {
        let draft = Draft()
        for (read, answer) in late { draft.take(await answer.value, of: read) }
        _ = await fill(draft, for: screen, order, waits: true)
        guard order.epoch == epoch else { return }
        _ = commit(draft, for: screen)
    }

    /// Takes what this iPhone's own files have of the screen (`HubRead.local`), before the hub is asked: the first frame
    /// of a launch has its icons.
    public func prime(_ screen: Screen) async {
        let epoch = epoch
        var asked: Set<String> = []
        while true {
            let wanted = needs(of: screen, draft: nil).reads.filter { read in
                read.local != nil && !slot(read).content.isSettled && asked.insert(read.key).inserted
            }
            guard !wanted.isEmpty else { return }
            for read in wanted {
                let value = await read.local?()
                guard epoch == self.epoch else { return }
                if let value, !slot(read).content.isSettled { slot(read).content = .value(value) }
            }
        }
    }

    private func isFresh(_ read: AnyHubRead, _ order: Order) -> Bool {
        let slot = slot(read)
        guard slot.content.isAnswer, let asOf = slot.asOf else { return false }
        // What the hub has none of it does not get from one minute to the next.
        if !order.again, case .none = slot.content, asOf.duration(to: now()) < Self.noneLasts { return true }
        return asOf >= order.notBefore
    }

    /// How long "the hub has none" is not asked for again by itself (a pull, `forget` and a change here ask at once).
    private static let noneLasts: Duration = .seconds(600)

    /// The answer to `read`: the one on its way when it was asked for late enough, else a new one.
    private func start(_ read: AnyHubRead, _ order: Order)
        -> (asked: ContinuousClock.Instant, task: Task<Outcome, Never>) {
        let asks = order.asks
        // A read made out of another one asks for that one: both share the answer on its way.
        let read = read.source?() ?? read
        let slot = slot(read)
        // One that may not ask the person is no use to a screen that needs the answer: it is dropped when the session ended.
        if let running = slot.running, running.asked >= order.notBefore, running.asks || !asks {
            return (running.asked, running.task)
        }
        let asked = now()
        let task = Task { @MainActor [host] in
            let result: Outcome.Result
            do {
                result = .answer(.value(try await host.call(asks, read.ask)))
            } catch is CancellationError {
                result = .dropped
            } catch let error as HubError where read.hasNone(error) {
                result = .answer(.none)
            } catch {
                result = .failure(error)
            }
            if slot.running?.asked == asked { slot.running = nil }
            return Outcome(asked: asked, result: result)
        }
        slot.running = (asked, asks, task)
        return (asked, task)
    }

    /// The task's value, or nil when it takes longer than `limit` (the task goes on).
    private static func first(of task: Task<Outcome, Never>, within limit: Duration) async -> Outcome? {
        await withCheckedContinuation { continuation in
            let once = Once<Outcome?>(continuation)
            Task { once.resume(await task.value) }
            Task {
                try? await Task.sleep(for: limit)
                once.resume(nil)
            }
        }
    }

    /// Resumes a continuation with the first value it gets.
    @MainActor
    private final class Once<Value: Sendable> {
        private var continuation: CheckedContinuation<Value, Never>?
        init(_ continuation: CheckedContinuation<Value, Never>) { self.continuation = continuation }
        func resume(_ value: Value) {
            continuation?.resume(returning: value)
            continuation = nil
        }
    }

    /// Shows the answers of a refresh, all in this turn of the main actor, and keeps them in the snapshot.
    private func commit(_ draft: Draft, for screen: Screen) -> [any Error] {
        var errors: [any Error] = []
        var changes: [(read: AnyHubRead, content: Content)] = []
        for (read, outcome) in draft.outcomes.values {
            let slot = slot(read)
            // An older word than what is shown.
            if let asOf = slot.asOf, outcome.asked < asOf { continue }
            switch outcome.result {
            case .answer(let content):
                slot.asOf = outcome.asked
                if !isSame(slot.content, content, read) { changes.append((read, content)) }
            case .failure(let error):
                let isRefusal = !((error as? HubError)?.isConnectivity ?? false)
                if slot.content.isAnswer, !(read.forgets && isRefusal) {
                    errors.append(error)
                } else if !isSame(slot.content, .failed(error), read) {
                    changes.append((read, .failed(error)))
                }
            case .late:
                if !slot.content.isSettled { changes.append((read, .late)) }
            case .dropped:
                break
            }
        }
        show(changes, screen: screen.name, isFirst: !isWhole(screen))
        return errors
    }

    private func show(_ changes: [(read: AnyHubRead, content: Content)], screen: String, isFirst: Bool) {
        guard !changes.isEmpty else { return }
        let keys = Set(changes.map(\.read.key))
        host.show(Change(screen: screen, keys: keys, isFirst: isFirst, inPlace: changes.allSatisfy(\.read.inPlace))) {
            for (read, content) in changes { slot(read).content = content }
        }
        host.keep { snapshot in
            for (read, content) in changes { Self.write(content, of: read, into: &snapshot) }
        }
        host.changed(keys)
    }

    private static func write(_ content: Content, of read: AnyHubRead, into snapshot: inout HubSnapshot) {
        guard let keep = read.keep else { return }
        switch content {
        case .value(let value):
            keep(&snapshot, value)
            snapshot.none?.remove(read.key)
        case .none:
            keep(&snapshot, nil)
            snapshot.none = (snapshot.none ?? []).union([read.key])
        case .failed:
            // What the hub refuses now is not kept either.
            if read.forgets { keep(&snapshot, nil) }
        case .unread, .late:
            break
        }
    }

    private func isSame(_ a: Content, _ b: Content, _ read: AnyHubRead) -> Bool {
        switch (a, b) {
        case (.value(let x), .value(let y)): read.same(x, y)
        case (.none, .none), (.late, .late), (.unread, .unread): true
        case (.failed(let x), .failed(let y)): (x as? HubError)?.code == (y as? HubError)?.code
        default: false
        }
    }

    // MARK: The person's own changes

    /// Shows a value at once: an action's answer, which carries the new state. Reads asked for before it are dropped.
    public func set<Value>(_ read: HubRead<Value>, _ value: Value) {
        let erased = read.erased
        let slot = slot(erased)
        slot.asOf = now()
        guard !isSame(slot.content, .value(value), erased) else { return }
        show([(erased, .value(value))], screen: "", isFirst: false)
    }

    /// Changes the value shown at once (a switch flips before the hub answered). Nothing when there is none.
    public func change<Value>(_ read: HubRead<Value>, _ change: (inout Value) -> Void) {
        guard var value = self[read] else { return }
        change(&value)
        set(read, value)
    }

    /// The next read asks for it again, whatever its age; what is shown stays.
    public func forget<Value>(_ read: HubRead<Value>) { slot(read.erased).asOf = nil }

    /// Forgets everything, and drops what is on its way: another person, or nobody, is signed in now.
    public func reset() {
        epoch += 1
        slots = [:]
        waiting = [:]
    }

    /// Writes every answer of this run into the snapshot: one that could not be written while they came (the iPhone was
    /// locked) has all of them from the start.
    public func keepAll() {
        let answered = slots.values.filter { $0.asOf != nil && $0.content.isAnswer }
        guard !answered.isEmpty else { return }
        host.keep { snapshot in
            for slot in answered { Self.write(slot.content, of: slot.read, into: &snapshot) }
        }
    }
}
