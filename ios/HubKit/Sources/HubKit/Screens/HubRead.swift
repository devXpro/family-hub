import Foundation

/// One answer of the hub that screens draw, named once: how it is asked for, which refusal means "the hub has none",
/// how long a screen that was never drawn waits for it, and what of it the snapshot keeps. `HubData` is the only one
/// that asks; the named reads are in `HubReads.swift`, and `Screen` says which of them a screen is made of.
///
/// A read can be made out of another one (`reduced`): the same answer, less of it, for a screen that draws only a word of
/// it and a snapshot that may keep only that word. Asking for either asks the hub once and shows both.
public struct HubRead<Value: Sendable & Equatable>: Sendable {
    /// Unique among the reads: the answer is kept under it.
    public let key: String
    let ask: @Sendable (any HubAPI) async throws -> Value
    /// The refusals that mean the hub has none of it (an older hub's 404): the screen is drawn without it, which is an
    /// answer like any other.
    var hasNone: @Sendable (HubError) -> Bool = { _ in false }
    /// How long a screen waits for it; nil: as long as it takes. Then it is drawn without it (or with what it showed), and
    /// the answer comes in when it is there. For a part that explains (why a service is down, asked of the service itself),
    /// never for one the screen is made of.
    var patience: Duration?
    /// A refusal takes away what is shown: the hub may have decided that this person sees it no more.
    var forgets = false
    /// Numbers that move by themselves (memory, a processor): they change where they stand, without a transition.
    var inPlace = false
    /// The answer from this iPhone's own files, before the hub is asked (the icons' cache).
    var local: (@Sendable () async -> Value?)?
    /// The answer as the snapshot has it; nil: not there. Without it the answer is never written to disk.
    var restore: (@Sendable (HubSnapshot) -> Value?)?
    /// Writes the answer into the snapshot (nil: the hub has none).
    var keep: (@Sendable (inout HubSnapshot, Value?) -> Void)?
    /// The read this one is made out of.
    private var source: Source?

    private struct Source: Sendable {
        let read: AnyHubRead
        let reduce: @Sendable (any Sendable) -> (any Sendable)?
    }

    init(_ key: String, _ ask: @escaping @Sendable (any HubAPI) async throws -> Value) {
        self.key = key
        self.ask = ask
    }

    /// The read with a change, for the definitions.
    func with(_ change: (inout Self) -> Void) -> Self {
        var copy = self
        change(&copy)
        return copy
    }

    /// A read of less of this answer, under its own key.
    func reduced<Less: Sendable & Equatable>(_ key: String, _ reduce: @escaping @Sendable (Value) -> Less) -> HubRead<Less> {
        var less = HubRead<Less>(key) { [ask] api in reduce(try await ask(api)) }
        less.hasNone = hasNone
        less.patience = patience
        less.source = .init(read: erased, reduce: { ($0 as? Value).map(reduce) })
        return less
    }

    /// The same read without its type, for lists of needs.
    var erased: AnyHubRead {
        var any = AnyHubRead(key: key, ask: { [ask] api in try await ask(api) }, hasNone: hasNone, patience: patience,
                             forgets: forgets, same: { ($0 as? Value) == ($1 as? Value) })
        any.inPlace = inPlace
        if let source {
            any.source = { source.read }
            any.reduce = source.reduce
        }
        if let local { any.local = { () async -> (any Sendable)? in await local() } }
        if let restore { any.restore = { (snapshot: HubSnapshot) -> (any Sendable)? in restore(snapshot) } }
        if let keep { any.keep = { (snapshot: inout HubSnapshot, value: (any Sendable)?) in keep(&snapshot, value as? Value) } }
        return any
    }
}

/// A `HubRead` without its type.
struct AnyHubRead: Sendable {
    let key: String
    let ask: @Sendable (any HubAPI) async throws -> any Sendable
    let hasNone: @Sendable (HubError) -> Bool
    let patience: Duration?
    let forgets: Bool
    let same: @Sendable (any Sendable, any Sendable) -> Bool
    var inPlace = false
    var local: (@Sendable () async -> (any Sendable)?)?
    var restore: (@Sendable (HubSnapshot) -> (any Sendable)?)?
    var keep: (@Sendable (inout HubSnapshot, (any Sendable)?) -> Void)?
    /// The read it is made out of (`HubRead.reduced`), and how.
    var source: (@Sendable () -> AnyHubRead)?
    var reduce: (@Sendable (any Sendable) -> (any Sendable)?)?
}

/// What a screen is made of: everything it draws, and everything that decides whether something of it is drawn («Screen
/// = one frame», docs/DESIGN.md §4.1). A screen is drawn when all of it is known, and a read of a screen changes it once,
/// with all of it together. Screens never ask the hub themselves.
public struct Screen: Sendable, Hashable {
    public let name: String
    let needs: @MainActor @Sendable (HubData.Known, HubData.Needs) -> Void

    /// - Parameter needs: names the reads (`need(.account)`), given what is known so far: a need may come out of another
    ///   one's answer (the own setup of each personal service). Asked again until nothing new is named.
    public init(_ name: String, needs: @escaping @MainActor @Sendable (HubData.Known, HubData.Needs) -> Void) {
        self.name = name
        self.needs = needs
    }

    public static func == (a: Screen, b: Screen) -> Bool { a.name == b.name }
    public func hash(into hasher: inout Hasher) { hasher.combine(name) }
}
