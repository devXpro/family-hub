import Foundation

// The fake hub's «all in one» card (`GET`/`PUT /api/account/bundle`): the services a person can tick, what they
// ticked, what is new since they last saved, and the step-up rule (only a change that adds a service asks for it).

extension FakeHub {
    /// The card's rows for a person: the services on and open to them. A service whose setup is not finished stays only
    /// when they ticked it before; the ones never saved show everything set up, ticked.
    private func bundleCandidates(_ v: MPerson) -> [(module: MModule, configured: Bool)] {
        visible(to: v.account).compactMap { m in
            let s = db.switches[switchIndex(v.account, m.id)]
            guard s.enabled, v.role == .owner || Self.allows(s.access, v) else { return nil }
            let personal = m.manifest.setupScope == .person
            return (m, personal ? connected(v, m.id) : configured(v.account, m.id))
        }.sorted { $0.module.id < $1.module.id }
    }

    private func bundleCard(_ v: MPerson) -> BundleCard {
        let choice = db.bundleChoices[v.id]
        let rows: [BundleModule] = bundleCandidates(v).compactMap { m, configured in
            let id = m.id
            let ticked = choice?.ticked.contains(id) ?? configured
            guard ticked || configured else { return nil }
            let isNew = choice.map { !$0.seen.contains(id) } ?? false
            return BundleModule(id: id, name: m.manifest.name, selected: ticked && !isNew, new: isNew,
                                needsSetup: ticked && !isNew && !configured)
        }
        return BundleCard(name: "Family Hub", mcpURL: "\(origin.string)/mcp/\(BundleCard.resourceID)",
                          saved: choice != nil, modules: rows)
    }

    public func bundle() async throws -> BundleCard {
        try await gate()
        let v = try viewer()
        guard conditions.bundle else { throw fail(404, "not_found", "no such route") }
        return bundleCard(v)
    }

    public func setBundle(modules: [String]) async throws -> BundleCard {
        try await gate()
        let v = try viewer()
        guard conditions.bundle else { throw fail(404, "not_found", "no such route") }
        let card = bundleCard(v)
        let known = Set(card.modules.map(\.id))
        guard modules.count <= 100, Set(modules).isSubset(of: known) else {
            throw fail(400, "invalid", "a service is not on the card")
        }
        let before = Set(card.selectedIDs)
        let after = Set(modules)
        // Only a change that adds a service asks for a fresh step-up.
        if !after.subtracting(before).isEmpty { try viewer(stepUp: true) }
        if conditions.bundleDelay > .zero { try await Task.sleep(for: conditions.bundleDelay) }
        db.bundleChoices[v.id] = MBundleChoice(ticked: after.sorted(), seen: bundleCandidates(v).map(\.module.id))
        db.bundleWrites.append(modules.joined(separator: ","))
        let added = after.subtracting(before).sorted()
        let removed = before.subtracting(after).sorted()
        if !added.isEmpty || !removed.isEmpty {
            var detail: [String: String] = [:]
            if !added.isEmpty { detail["added"] = added.joined(separator: ",") }
            if !removed.isEmpty { detail["removed"] = removed.joined(separator: ",") }
            audit("bundle.update", account: v.account, target: v.id, detail: detail)
        }
        return bundleCard(v)
    }

    /// Every write of the card the hub saved so far, oldest first: the ticked ids joined by ",".
    public func receivedBundleWrites() -> [String] { db.bundleWrites }

    // MARK: Staging (screenshots and tests)

    /// Whether the hub has the bundle's routes (off: an older hub, both answer 404).
    public func stageBundleRoutes(offered: Bool) { update { $0.bundle = offered } }

    /// How long a write of the card takes before the hub answers.
    public func stageBundleDelay(_ delay: Duration) { update { $0.bundleDelay = delay } }

    /// Sets what the viewer saved on the card: `ticked` ids, with `new` ids on the card that they have not seen yet.
    public func stageBundle(ticked: [String], new: [String] = []) {
        guard let id = db.viewer, let v = db.people.first(where: { $0.id == id }) else { return }
        let all = bundleCandidates(v).map(\.module.id)
        db.bundleChoices[v.id] = MBundleChoice(ticked: ticked, seen: all.filter { !new.contains($0) })
    }

    /// Adds connections in one step (a reader never sees half of them): of a person (the viewer by default) to a module,
    /// or to the bundle (`module` = `all`). `replacingSeparate` first drops the viewer's connections to services (the
    /// demo has a few), leaving the bundle's.
    public func stageConnections(_ specs: [(module: String, assistant: String, person: String?, ago: TimeInterval)],
                                 replacingSeparate: Bool = false) {
        guard let viewerID = db.viewer, let v = db.people.first(where: { $0.id == viewerID }) else { return }
        if replacingSeparate { stageNoSeparateConnections() }
        for spec in specs {
            db.seq += 1
            db.grants.append(MGrant(grantID: "grt_staged\(db.seq)", account: v.account, person: spec.person ?? v.id,
                                    module: spec.module, assistant: spec.assistant,
                                    clientName: spec.assistant == "claude" ? "Claude" : "ChatGPT",
                                    createdAt: now().addingTimeInterval(-spec.ago),
                                    lastUsedAt: now().addingTimeInterval(-spec.ago / 8)))
        }
    }

    /// One connection (see `stageConnections`).
    public func stageConnection(module: String, assistant: String, person: String? = nil, ago: TimeInterval = 86400) {
        stageConnections([(module, assistant, person, ago)])
    }

    /// Removes the viewer's connections to the services (the demo has a few), leaving the bundle's.
    public func stageNoSeparateConnections() {
        guard let id = db.viewer else { return }
        db.grants.removeAll { $0.person == id && $0.module != BundleCard.resourceID }
    }
}
