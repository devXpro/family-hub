import Foundation

// FakeHub's setup codes (docs/CONTRACT.md "Setup codes"): a sample module whose personal setup links another device.
// Its first step takes a phone number; its second shows a pairing code (a `code` field, its value in the answer's
// `codes`) and waits, with only that field, until the other device is linked: with `.afterReads`, once the app has read
// the step that many times (a read is a GET: the sheet's own re-read or "Check"). The hub's own rules are in
// FakeHub.swift: a PUT that names a code's key is refused (400 `invalid`), a sign-out sends every other key "", and no
// code is shown while the module is off for the viewer.

/// How the linked-device sample finishes its waiting step.
public enum SetupCodeLinking: Sendable, Equatable {
    /// No read links it: the step waits for as long as the sheet shows it.
    case never
    /// The step's n-th read links it.
    case afterReads(Int)
}

extension FakeData {
    static let linkedID = "linked"

    /// The pairing code the sample shows.
    static let linkedCode = "K7QM-2X9P"

    /// A personal setup in two steps: a phone number, then a pairing code to type on the other device.
    static let linked = Manifest(
        id: linkedID, name: "Linked device", description: "A sample service that links another device of yours.",
        version: "0.1.0",
        tools: [ManifestTool(name: "status", title: "Status", access: "read")],
        storage: Manifest.Storage(volume: true),
        setup: [
            ManifestSetupField(key: "phone", label: label("Номер телефона", "Phone number"), type: .text,
                               required: true, step: "phone"),
            ManifestSetupField(key: "pairing", label: label("Код привязки", "Pairing code"), type: .code,
                               step: "pair"),
        ],
        setupScope: .person,
        setupSteps: [
            SetupStep(id: "phone", note: label("Номер телефона, на котором установлено другое приложение.",
                                               "The phone number the other device uses.")),
            SetupStep(id: "pair", note: label("Введите этот код на другом устройстве: Настройки → Связанные устройства.",
                                              "Type this code on your other device: Settings → Linked devices.")),
        ])
}

extension FakeHub {
    /// Offers the linked-device sample to Alice's family (on for the family, nobody linked yet).
    public func offerSetupCode(_ linking: SetupCodeLinking = .never) {
        db.linking = linking
        db.setupCodes[FakeData.linkedID] = ["pairing": FakeData.linkedCode]
        guard !db.modules.contains(where: { $0.id == FakeData.linkedID }) else { return }
        db.modules.append(MModule(id: FakeData.linkedID, repo: "github.com/example/linked-module", path: "",
                                  commit: FakeData.commitOf("linked-0.1.0"), state: .running,
                                  deployedAt: now().addingTimeInterval(-86_400),
                                  visibility: Visibility(all: false, accounts: ["acc_family"]),
                                  manifest: FakeData.linked))
        db.switches.append(MSwitch(account: "acc_family", module: FakeData.linkedID, enabled: true, set: [:],
                                   healthy: true))
    }

    /// The module's manifest declares no setup any more (as a password vault's): `has_setup: false` in the account.
    public func dropSetup(module: String) {
        guard let i = db.modules.firstIndex(where: { $0.id == module }) else { return }
        db.modules[i].manifest.setup = []
    }

    /// Every setup PUT that reached the hub so far, oldest first: `module:key,key` (the keys sorted, no values).
    public func receivedSetupPuts() -> [String] { db.setupPuts }

    /// The hub answers `reads` more reads of the sample's waiting step, then 429 `rate_limited` with this Retry-After
    /// (the hub's limit of setup reads); nil lifts it.
    public func limitCodeStepReads(_ reads: Int?, retryAfter: Int = 5) {
        db.linkReadLimit = reads.map { ($0, retryAfter) }
    }

    /// The reads of the sample's waiting step fail with 502 `upstream` (the module does not answer), or answer again.
    public func failCodeStepReads(_ on: Bool) {
        db.linkReadsFail = on
    }

    /// A read of the sample's waiting step (a GET: the sheet's own or "Check"): past the limit a 429; while they fail a
    /// 502; with `.afterReads(n)`, the n-th one links the device.
    func readCodeStep(_ v: MPerson, _ module: String) throws {
        guard module == FakeData.linkedID,
              let i = db.personal.firstIndex(where: { $0.account == v.account && $0.person == v.id && $0.module == module }),
              db.personal[i].step == "pair"
        else { return }
        if db.linkReadsFail { throw fail(502, "upstream", "the module did not answer", module: module) }
        if let limit = db.linkReadLimit {
            guard limit.left > 0 else {
                throw HubError(code: .rateLimited, status: 429, message: "too many setup reads",
                               retryAfter: limit.retryAfter)
            }
            db.linkReadLimit?.left -= 1
        }
        guard case .afterReads(let n)? = db.linking else { return }
        db.linkReads += 1
        if db.linkReads >= n { link(i) }
    }

    /// The sample's two steps: the phone moves on to the code; on the code only a read links it.
    func linkedPut(_ i: Int, setup: [ManifestSetupField], values: [String: String]) {
        if Self.signOut(setup, values) {
            db.personal[i].set = [:]
            db.personal[i].step = nil
            db.personal[i].error = nil
            db.personal[i].configured = false
            db.linkReads = 0
            return
        }
        db.personal[i].error = nil
        if (db.personal[i].step ?? "phone") == "phone" {
            if let phone = values["phone"], !phone.isEmpty {
                db.personal[i].set = ["phone": true]
                db.personal[i].step = "pair"
                db.personal[i].configured = false
                db.linkReads = 0
            }
            return
        }
    }

    private func link(_ i: Int) {
        db.personal[i].step = nil
        db.personal[i].configured = true
    }
}
