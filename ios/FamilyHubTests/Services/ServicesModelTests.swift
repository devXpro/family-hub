import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// C1 and C2's data on FakeHub's scenarios: the cards, their order, how each looks, the empty states, the switch,
/// revoking a connection and leaving a service.
@Suite("Services: the list and a service's page")
@MainActor
struct ServicesModelTests {
    private func ready(_ scenario: FakeHub.Scenario, origin: HubOrigin = TestOrigins.main)
        async throws -> (TestApp, ServicesModel, FakeHub) {
        let fake = FakeHub(scenario: scenario, stepUpFresh: true, origin: origin)
        let app = await TestApp.make([fake])
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        let model = ServicesModel(hub: hub, app: app.model)
        await model.load()
        return (app, model, fake)
    }

    @Test func aSwitchTheHubTookStaysWhereItWasPutWhenNothingCanBeReadAfter() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true, origin: TestOrigins.main)
        let scripted = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: [scripted])
        let model = ServicesModel(hub: try #require(app.model.active), app: app.model)
        await model.load()
        let card = try #require(model.card("photos"))
        #expect(model.isOn(card))
        await scripted.fail("account", with: .unreachable(), times: 3)
        await model.setEnabled(card, false)
        #expect(model.switching.isEmpty)
        #expect(model.card("photos")?.enabled == false, "the hub has it off")
        #expect(try await fake.account().modules.first { $0.id == "photos" }?.enabled == false)
    }

    @Test func oneHangingServiceHoldsBackNeitherAPullNorASwitch() async throws {
        let fake = FakeHub(scenario: .trouble, stepUpFresh: true, origin: TestOrigins.main)
        let scripted = ScriptedHub(fake)
        let app = await TestApp.make([fake], scripted: [scripted])
        let model = ServicesModel(hub: try #require(app.model.active), app: app.model)
        await model.load()
        let diary = try #require(model.card("school"))
        let why = try #require(model.detail(diary))
        // The services asked why they are unwell do not answer.
        await scripted.hold("moduleStatus")
        try await fake.setModuleEnabled(id: "photos", enabled: false)
        let began = ContinuousClock.now
        await model.load(force: true)
        #expect(model.card("photos")?.enabled == false)
        #expect(model.detail(diary) == why, "what it said before stays")
        #expect(began.duration(to: .now) < .seconds(6))
        await scripted.release("moduleStatus")
    }

    // MARK: Pure rules

    @Test func theLookFollowsTheWebsOrder() {
        #expect(ServiceLook(enabled: false, configured: true, healthy: true) == .off)
        #expect(ServiceLook(enabled: true, configured: false, healthy: false) == .setup)
        #expect(ServiceLook(enabled: true, configured: true, healthy: false) == .down)
        #expect(ServiceLook(enabled: true, configured: true, healthy: true) == .ok)
    }

    @Test func theEmptyWordsDependOnWhoLooks() {
        #expect(ServicesEmpty(superadmin: true, owner: true, offered: 0) == .admin)
        #expect(ServicesEmpty(superadmin: false, owner: true, offered: 3) == .nothingOffered)
        #expect(ServicesEmpty(superadmin: false, owner: false, offered: 0) == .nothingOffered)
        #expect(ServicesEmpty(superadmin: false, owner: false, offered: 2) == .member)
    }

    @Test func aMemberHearsWhenTheFamilysServiceIsNotSetUp() {
        #expect(ServicesModel.hint(personal: false, look: .setup, owner: false).key == "connect.not_configured.member")
        #expect(ServicesModel.hint(personal: false, look: .setup, owner: true).key == "connect.hint")
        #expect(ServicesModel.hint(personal: true, look: .setup, owner: false).key == "connect.hint")
        #expect(ServicesModel.hint(personal: false, look: .ok, owner: false).key == "connect.hint")
    }

    @Test func aCardIsNamedAsItsTab() {
        let photos = AccountModule(id: "photos", name: "Photos", description: "", enabled: true, configured: true,
                                   healthy: true, mcpURL: "https://hub.example.org/mcp/photos",
                                   tab: ModuleTab(title: ["en": "Pictures"], icon: "image"))
        let notes = AccountModule(id: "notes", name: "Notes", description: "", enabled: true, configured: true,
                                  healthy: true, mcpURL: "https://hub.example.org/mcp/notes")
        let account = Account(id: "acc", name: "Rivera", members: [], invites: [], modules: [photos, notes], leaving: [])
        #expect(ServiceCard.cards(account).map(\.name) == ["Pictures", "Notes"])
    }

    @Test func cardsListModulesThenWhatIsLeftToLeave() {
        let m = { (id: String, name: String, enabled: Bool) in
            AccountModule(id: id, name: name, description: "", enabled: enabled, configured: true, healthy: true,
                          mcpURL: "https://hub.example.org/mcp/\(id)")
        }
        let account = Account(id: "acc", name: "Rivera", members: [], invites: [],
                              modules: [m("zeta", "Zeta", true), m("alpha", "Alpha", false), m("beta", "Beta", true)],
                              leaving: [LeavingModule(id: "alpha", name: "Alpha", hidden: false),
                                        LeavingModule(id: "gone", name: "Gone", hidden: true)])
        let cards = ServiceCard.cards(account)
        #expect(cards.map(\.id) == ["zeta", "alpha", "beta", "gone"])
        #expect(cards[1].canOnlyLeave && !cards[1].isBare)
        #expect(cards[3].isBare && cards[3].canOnlyLeave && cards[3].isPersonal)
        // The owner sees everything, the enabled first, then by name; a member sees the enabled and the bare cards.
        #expect(ServiceCard.shown(cards, owner: true).map(\.id) == ["beta", "zeta", "alpha", "gone"])
        #expect(ServiceCard.shown(cards, owner: false).map(\.id) == ["beta", "zeta", "gone"])
    }

    @Test func connectionsAreRevokedByTheirPersonOrTheOwner() {
        let grant = Connection(id: "g", resource: ResourceRef(id: "school"), assistant: "claude", clientName: "Claude",
                               person: PersonRef(id: "per_bob", name: "Bella"))
        let site = Connection(id: "lk_1", resource: ResourceRef(id: "school"), assistant: "site", clientName: "",
                              label: "Homework", person: PersonRef(id: "per_bob", name: "Bella"))
        #expect(grant.canRevoke(viewer: "per_bob", owner: false))
        #expect(!grant.canRevoke(viewer: "per_carlos", owner: false))
        #expect(grant.canRevoke(viewer: "per_alice", owner: true))
        #expect(!site.canRevoke(viewer: "per_bob", owner: false))
        #expect(site.canRevoke(viewer: "per_alice", owner: true))
        #expect(grant.displayName == "Claude" && site.displayName == "Homework")
    }

    // MARK: On FakeHub

    @Test func theOwnerSeesTheFamilysServicesWorking() async throws {
        let (_, model, _) = try await ready(.default)
        // By the shown name: the diary's tab («Дневник» / "Diary") sorts before «Фотоальбом».
        #expect(model.cards.map(\.id) == ["school", "photos"])
        for card in model.cards {
            #expect(model.look(card) == .ok)
            #expect(model.detail(card) == nil)
        }
        let school = try #require(model.card("school"))
        #expect(model.connections(of: school)?.map(\.id).sorted() == ["grt_alice_school", "grt_bob_school"])
        #expect(model.setupState(school).configured == true)
    }

    @Test func aServiceInTroubleSaysWhy() async throws {
        let (_, model, _) = try await ready(.trouble)
        let school = try #require(model.card("school"))
        let photos = try #require(model.card("photos"))
        #expect(model.look(school) == .setup)
        #expect(model.setupState(school).warns)
        #expect(model.look(photos) == .down)
        #expect(model.detail(photos) == "The portal does not answer (HTTP 503).")
    }

    @Test func aPersonalServiceLooksByTheViewersOwnSetup() async throws {
        let (_, owner, _) = try await ready(.personal)
        let notes = try #require(owner.card("notes"))
        #expect(owner.look(notes) == .setup)
        #expect(owner.setupState(notes).configured == false)
        let (_, member, _) = try await ready(.personalMember)
        #expect(member.look(try #require(member.card("notes"))) == .ok)
    }

    @Test func aMemberSeesOnlyTheirOwnConnections() async throws {
        let (_, model, _) = try await ready(.member)
        let school = try #require(model.card("school"))
        let list = try #require(model.connections(of: school))
        #expect(list.map(\.id) == ["grt_bob_school"])
        #expect(list.allSatisfy(model.canRevoke))
    }

    @Test func anEmptyHubOffersTheSuperadminAnInstall() async throws {
        let (_, model, _) = try await ready(.fresh)
        #expect(model.cards.isEmpty)
        #expect(model.empty == .admin)
    }

    @Test func theSwitchWritesAndTheAccountIsReadAgain() async throws {
        let (_, model, fake) = try await ready(.default)
        let photos = try #require(model.card("photos"))
        await model.setEnabled(photos, false)
        #expect(model.card("photos")?.enabled == false)
        #expect(model.look(try #require(model.card("photos"))) == .off)
        #expect(try await fake.account().modules.first { $0.id == "photos" }?.enabled == false)
        #expect(model.error == nil)
    }

    @Test func aCancelledStepUpFlipsTheSwitchBackSilently() async throws {
        let (app, model, fake) = try await ready(.default)
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await model.setEnabled(try #require(model.card("photos")), false)
        #expect(model.card("photos")?.enabled == true)
        #expect(model.error == nil)
        #expect(try await fake.account().modules.first { $0.id == "photos" }?.enabled == true)
    }

    @Test func revokingAConnectionRemovesIt() async throws {
        let (app, model, fake) = try await ready(.default)
        let school = try #require(model.card("school"))
        let bobs = try #require(model.connections(of: school)?.first { $0.id == "grt_bob_school" })
        #expect(model.isOthers(bobs) && model.canRevoke(bobs))
        await model.revoke(bobs)
        #expect(model.connections(of: school)?.map(\.id) == ["grt_alice_school"])
        #expect(try await fake.connections().contains { $0.id == "grt_bob_school" } == false)
        #expect(app.model.toast?.text == "Claude disconnected")
    }

    @Test func leavingASwitchedOffServiceSignsOutAndTheCardGoes() async throws {
        let (app, model, fake) = try await ready(.personalOff)
        let notes = try #require(model.card("notes"))
        #expect(notes.isBare && notes.canOnlyLeave)
        #expect(model.cards.map(\.id).contains("notes"))
        #expect(await model.leave(notes))
        #expect(model.card("notes") == nil)
        #expect(try await fake.account().leaving.isEmpty)
        #expect(app.model.toast != nil)
    }
}
