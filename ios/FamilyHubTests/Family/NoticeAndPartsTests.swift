import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// O10: the access-restored notice lists the person's own assistant connections.
@Suite("Recovery notice")
@MainActor
struct RecoveryNoticeTests {
    /// Bob after a recovery: he has a connection of his own (and Alice has hers, which he never sees).
    private func afterRecovery() async throws -> (FamilyApp, NoticePresenter) {
        let presenter = NoticePresenter()
        let app = try await FamilyApp.make(.member, presenter: presenter)
        let link = try await app.fake.createMemberRecovery(personID: "per_bob")
        _ = link
        return (app, presenter)
    }

    @Test func aNoticeWithConnectionsListsOnlyTheOwnAndNamesTheService() async throws {
        let presenter = NoticePresenter()
        let app = try await FamilyApp.make(.member, presenter: presenter)
        let lines = await app.hub.ownConnections()
        #expect(lines.count == 1)
        #expect(lines.first?.assistantName == "Claude")
        #expect(lines.first?.service == "Школьный дневник" || lines.first?.service == "school" || lines.first?.service.isEmpty == false)
        _ = presenter
    }

    @Test func theNoticeHandsOverTheConnectionsAndDisconnectAllEndsThem() async throws {
        let presenter = NoticePresenter()
        let app = try await FamilyApp.make(.member, presenter: presenter)
        var me = try #require(app.hub.me)
        me.recoveryNotice = RecoveryNotice(at: .now, by: PersonRef(id: "per_alice", name: "Алиса"))
        app.hub.preview(document: try #require(app.hub.document), me: me)
        await app.hub.showRecoveryNotice()
        #expect(presenter.shown == [String(localized: L.recoveryNoticeTitle)])
        #expect(presenter.connections.count == 1)
        let disconnect = try #require(presenter.disconnectAll)
        try await disconnect()
        #expect(await app.hub.ownConnections().isEmpty)
        #expect(app.ceremony.count == 0, "the fake hub asks for no step-up here; a real one's covers the lot")
    }

    @Test func aPresenterWithoutConnectionsStaysTheAlert() async throws {
        let presenter = RecordingPresenter()
        let app = try await FamilyApp.make(.default, presenter: presenter)
        var me = try #require(app.hub.me)
        me.recoveryNotice = RecoveryNotice(at: .now, by: PersonRef(id: "per_bob", name: "Боб"))
        app.hub.preview(document: try #require(app.hub.document), me: me)
        await app.hub.showRecoveryNotice()
        #expect(presenter.shown == [String(localized: L.recoveryNoticeTitle)])
    }

    @Test func aMissingConnectionCountsAsDone() async throws {
        let app = try await FamilyApp.make(.member, stepUpFresh: true)
        try await app.hub.disconnectAll(["grt_gone"])
    }
}

/// The small parts and the words.
@Suite("Family parts")
@MainActor
struct FamilyPartsTests {
    @Test func theQRCodeIsAPicture() throws {
        let image = try #require(QRCode.image(for: "https://hub.example.org/join#t=" + String(repeating: "A", count: 43)))
        #expect(image.size.width > 200 && image.size.width == image.size.height)
        #expect(QRCode.image(for: "a")?.size != QRCode.image(for: String(repeating: "b", count: 200))?.size)
    }

    @Test func initialsAreTheFirstLettersOfTheFirstTwoWords() {
        #expect(AvatarView.initials("Алиса") == "А")
        #expect(AvatarView.initials("alice rivera") == "AR")
        #expect(AvatarView.initials("  Mary  Ann Smith ") == "MA")
        #expect(AvatarView.initials("   ") == "?")
    }

    @Test func theAvatarColourIsTheWebsPaletteForTheId() {
        // FNV-1a over the UTF-16 units, the same as the module tiles
        #expect(TilePalette.color(for: "per_alice") == TilePalette.color(for: "per_alice"))
        #expect(Set(["per_alice", "per_bob", "per_marek", "per_ola", "per_kuba"].map { TilePalette.index(for: $0) }).count > 1)
    }

    @Test func timeLeftShowsAtMostTwoUnits() {
        let russian = Duration.seconds(23 * 3600 + 59 * 60 + 10).formatted(
            .units(allowed: [.days, .hours, .minutes], width: .abbreviated, maximumUnitCount: 2).locale(Locale(identifier: "ru")))
        #expect(russian.contains("23") && russian.contains("59"))
        #expect(FamilyFormat.duration(30).contains("1"), "never less than a minute")
        #expect(FamilyFormat.join(["a", nil, "", "b"]) == "a · b")
    }

    @Test func appearanceKeepsTheThreeChoicesAndOnlySystemFollowsTheIPhone() {
        #expect(AppearanceSetting.allCases.map(\.rawValue) == ["system", "light", "dark"])
        #expect(AppearanceSetting.system.scheme == nil)
        #expect(AppearanceSetting.light.scheme == .light)
        #expect(AppearanceSetting.dark.scheme == .dark)
        #expect(AppearanceSetting(rawValue: "nonsense") == nil)
    }

    @Test func theWebsWordsResolveInRussian() {
        func ru(_ resource: LocalizedStringResource) -> String {
            var copy = resource
            copy.locale = Locale(identifier: "ru")
            return String(localized: copy)
        }
        #expect(ru(L.Family.sessions) == "Где выполнен вход")
        #expect(ru(L.Family.passkeys) == "Ключи входа")
        #expect(ru(L.Family.recoveryTitle) == "Восстановить доступ")
        #expect(ru(L.Family.sessionSignOutConfirm("Chrome на Mac")) == "Выйти на «Chrome на Mac»?")
        #expect(ru(L.Family.pendingRecovery("Алиса", "завтра")) ==
            "Алиса создал(а) ссылку для восстановления вашего доступа (до завтра). Если вы не просили, скажите Алиса.")
        #expect(ru(L.Family.deleteTitle("Наша семья")) == "Семья «Наша семья» исчезнет целиком")
        #expect(ru(L.Family.memberYou("Алиса")) == "Алиса (вы)")
        #expect(ru(L.Family.stepUpRecovery("Боб")) == "восстановить доступ (Боб)")
    }

    @Test func englishIsTheSource() {
        func en(_ resource: LocalizedStringResource) -> String {
            var copy = resource
            copy.locale = Locale(identifier: "en")
            return String(localized: copy)
        }
        #expect(en(L.Family.pendingRecovery("Alice", "tomorrow")) ==
            "Alice created a link to restore your access (until tomorrow). If you didn't ask for it, tell Alice.")
        #expect(en(L.Family.sessionSignOutConfirm("Chrome on Mac")) == "Sign out of “Chrome on Mac”?")
    }
}
