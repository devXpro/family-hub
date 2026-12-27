import Foundation

/// `GET /api/admin/modules/{id}/workers` (the superadmin's sessions admin, UI0 §2.2): the server's limit of the module's
/// first kind of worker, the manifest's most, and the workers that run, of every family.
public struct AdminWorkers: Sendable, Hashable, Decodable {
    /// How many run at once (1...`max`).
    public var limit: Int
    /// The most the module allows.
    public var max: Int
    public var workers: [AdminWorker]

    public init(limit: Int, max: Int, workers: [AdminWorker]) {
        self.limit = limit
        self.max = max
        self.workers = workers
    }

    enum CodingKeys: String, CodingKey { case limit, max, workers }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        limit = try c.decodeIfPresent(Int.self, forKey: .limit) ?? 0
        max = try c.decodeIfPresent(Int.self, forKey: .max) ?? 0
        workers = try c.decodeList([AdminWorker].self, forKey: .workers)
    }

    /// The workers that run (a stopping or starting one does not count).
    public var runningCount: Int { workers.filter { $0.state == .running }.count }
}

/// One worker: the family's and the person's names (never their ids), the person's colour in their own family's order,
/// since when it runs, its state and the module's hold.
public struct AdminWorker: Sendable, Hashable, Decodable, Identifiable {
    public enum State: String, Sendable, Hashable {
        case starting, running, stopping
        /// A state of a newer hub.
        case other
    }

    public var id: String
    public var family: String
    public var person: String
    /// The person's `PeoplePalette` index; nil when the person is gone.
    public var color: Int?
    public var since: Date?
    public var state: State
    /// The module keeps the session open until then (display only); nil: no hold.
    public var holdUntil: Date?

    public init(id: String, family: String, person: String, color: Int? = nil, since: Date? = nil,
                state: State = .running, holdUntil: Date? = nil) {
        self.id = id
        self.family = family
        self.person = person
        self.color = color
        self.since = since
        self.state = state
        self.holdUntil = holdUntil
    }

    enum CodingKeys: String, CodingKey {
        case id, family, person, color, since, state
        case holdUntil = "hold_until"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        family = try c.decodeIfPresent(String.self, forKey: .family) ?? ""
        person = try c.decodeIfPresent(String.self, forKey: .person) ?? ""
        color = (try? c.decodeIfPresent(Int.self, forKey: .color)).flatMap { $0 }
            .flatMap { PeoplePalette.entries.indices.contains($0) ? $0 : nil }
        since = try? c.decodeIfPresent(Date.self, forKey: .since)
        state = State(rawValue: (try? c.decodeIfPresent(String.self, forKey: .state)) ?? "") ?? .other
        holdUntil = (try? c.decodeIfPresent(Date.self, forKey: .holdUntil)) ?? nil
    }
}
