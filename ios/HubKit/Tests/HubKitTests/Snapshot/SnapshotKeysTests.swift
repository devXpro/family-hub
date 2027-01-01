import Foundation
import Testing
@testable import HubKit

/// The structural guard of "nothing secret on disk": the JSON keys of a full snapshot, read from FakeHub's scenarios,
/// are exactly the checked-in allowlist, and none of them is a banned one. A new field in any kept model makes this
/// fail until it is reviewed and added here.
@Suite("Snapshots: the keys on disk")
struct SnapshotKeysTests {
    /// Every key a snapshot file may hold (map keys such as module ids and language tags aside).
    static let allowed: Set<String> = [
        "access", "account", "accounts", "actions", "admin", "alert", "alerts", "all", "allowlist", "api_level", "app",
        "app_attest", "app_connect", "app_store_url", "assistant", "badge", "call", "client", "client_name", "commit",
        "configured", "confirm", "connections", "created_at", "created_by", "csrf_header", "current", "deployed_at",
        "description", "detail", "deviceLinks", "device_links", "devices", "document", "emoji", "empty", "enabled",
        "enabled_in", "expires_at", "footer", "form", "form_fields", "gatekeeper", "grant_id", "healthy", "icon", "icons", "id", "invites",
        "joined_at", "kept", "kept_in", "kind", "kinds", "label", "last_seen_at", "last_used_at", "leaving", "live", "mcp_url",
        "me", "members", "mode", "module", "modules", "name", "native_level", "native_sessions", "note", "notify", "origin",
        "ownSetups", "owners", "page", "passkeys", "path", "patterns", "pending_recovery", "people", "people_colors", "person", "personID", "pinned", "platform",
        "public_url", "push", "recovery", "refresh_after", "repo", "resource", "ring", "role", "rows", "rp_id",
        "scheme", "secrets", "sections", "self_delete", "serviceDetails", "session_scheme", "sessions", "setup_errors",
        "setup_scope", "setup_steps", "since", "state", "style", "subtitle", "superadmin", "tab", "tab_pages", "tab_pins", "tabs", "text",
        "title", "tone", "version", "visibility", "watch_alerts", "you",
        // The demo's: a deployed module's release tag, and the polished rows (a person's colour and initial, a lead's
        // symbol or monogram and its colour key, a section's preview, a row's tap).
        "color", "initial", "lead", "lead.key", "monogram", "preview", "symbol", "tag", "tap",
        // Discovery's `live` (the hub serves the live session viewer, UI0 §2.3): a flag, not a session.
        "live",
        // A module's `has_setup` (its manifest has setup fields): a flag. A setup's `codes` are never kept.
        "has_setup",
        // Discovery's «Screen = one frame» flags (hub v1.25.0): what the hub supports, never a rev.
        "tab_etag", "tab_pages_batch", "tab_action_page",
        // The «all in one» card: its name and address, the services' ids, names and ticks.
        "bundle", "saved", "selected", "new", "needs_setup",
        // The one word of each tunnel's row, the two numbers of the «Resources» row, and the reads the hub has none of.
        "tunnelPhases", "resources", "mem", "cpu", "none",
        // A tab's shape without its payloads: a row's link is only marked (an action the app runs itself is marked
        // `held`; the scenarios' tabs have none, `TabElementsTests` checks it).
        "link_held",
        // The shapes of the tabs and of the rows' pages: stand-in letters and nothing else (`TabShapeTests`).
        "tabShapes", "pageShapes", "held", "blocks", "type", "facts", "value", "mono", "caption", "steps",
        "edit",
    ]

    /// Keys that must never be on disk.
    static let banned: Set<String> = [
        "token", "session", "session_token", "secret", "password", "code", "code_verifier", "verifier", "challenge",
        "attestation", "key_id", "seal_key", "voip_token", "alert_token", "chat_id", "values", "url", "invite_url",
        "recovery_code", "capability", "recovery_notice", "key",
    ]

    /// The scenarios whose union fills every optional the fakes know.
    static let scenarios: [FakeHub.Scenario] = [
        .default, .member, .pendingRecovery, .personal, .personalMember, .trouble, .recoveryLive, .notSetUp,
        .demo,
    ]

    private static let clock = Date(timeIntervalSince1970: 1_796_000_000)

    /// A full snapshot of one scenario: the tabs' documents, and everything that reading every screen of the app keeps
    /// (`HubData`), so a read that begins to keep something is seen here.
    @MainActor
    private func snapshot(_ scenario: FakeHub.Scenario) async throws -> HubSnapshot? {
        let hub = FakeHub(scenario: scenario, origin: HubOrigin("https://hub.example.org")!, now: { Self.clock })
        guard let me = try? await hub.me() else { return nil }
        let phone = await ScreensTests.Phone(hub, personID: me.person.id)
        phone.snapshot.document = phone.document
        let data = phone.launch()
        for (screen, _) in ScreensTests.screens(superadmin: me.person.superadmin, owner: me.person.role == .owner) {
            await data.refresh(screen)
        }
        var s = phone.snapshot
        for module in s.account?.modules ?? [] where module.tab != nil && module.enabled {
            s.setTab(module.id, language: "en", try? await hub.tab(moduleID: module.id, language: "en"))
            s.setPageShape(module.id, section: "s", TabShapeTests.page.shape)
        }
        s.ownSetups = Dictionary(uniqueKeysWithValues: (s.account?.modules ?? []).map { ($0.id, .configured) })
        s.serviceDetails = Dictionary(uniqueKeysWithValues: (s.account?.modules ?? []).map { ($0.id, "Down.") })
        return s
    }

    /// The keys of an encoded value; the keys of maps (module ids, language tags, error codes) are data, not keys. A
    /// row's or a page's `lead.key` is the colour key of a monogram, not a secret: it is listed as the path `lead.key`,
    /// so the banned `key` stays banned everywhere else.
    static func keys(_ value: Any, mapDepth: Int = 0, parent: String? = nil, into set: inout Set<String>) {
        if let object = value as? [String: Any] {
            for (key, child) in object {
                if mapDepth > 0 {
                    keys(child, mapDepth: mapDepth - 1, into: &set)
                    continue
                }
                set.insert(parent == "lead" && key == "key" ? "lead.key" : key)
                let maps = ["tabs": 2, "setup_errors": 2, "people_colors": 1, "serviceDetails": 1, "ownSetups": 1, "icons": 1, "note": 1,
                            "tunnelPhases": 1, "tabShapes": 1, "pageShapes": 2]
                let depth = maps[key] ?? (key == "title" && child is [String: Any] ? 1 : 0)
                keys(child, mapDepth: depth, parent: key, into: &set)
            }
        } else if let array = value as? [Any] {
            for child in array { keys(child, mapDepth: mapDepth, parent: parent, into: &set) }
        }
    }

    @Test func theKeysOnDiskAreExactlyTheAllowedOnes() async throws {
        var found = Set<String>()
        for scenario in Self.scenarios {
            guard let s = try await snapshot(scenario) else { continue }
            let data = try HubJSON.encoder().encode(s)
            let json = try JSONSerialization.jsonObject(with: data)
            Self.keys(json, into: &found)
        }
        #expect(found.isDisjoint(with: Self.banned), "banned keys: \(found.intersection(Self.banned).sorted())")
        #expect(found.subtracting(Self.allowed).isEmpty, "new keys: \(found.subtracting(Self.allowed).sorted())")
        #expect(Self.allowed.subtracting(found).isEmpty, "keys gone: \(Self.allowed.subtracting(found).sorted())")
    }
}
