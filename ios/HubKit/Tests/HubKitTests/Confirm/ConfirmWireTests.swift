import Foundation
@testable import HubKit
import Testing

/// The wire of confirmations in the app's clients: the push's kind and checks, the public routes over HTTPS with the
/// capability, 409 and 410 as outcomes, the session's routes, the device keys in the registration and the device.
@Suite("Confirm: the wire")
struct ConfirmWireTests {
    static let cap = String(repeating: "C", count: 43)

    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome)
        -> (PublicNotifyClient, RequestLog, HubOrigin) {
        let log = RequestLog()
        let (origin, config) = StubURLProtocol.register { r, b in
            log.add(r, b)
            return answer(r, b)
        }
        return (PublicNotifyClient(identity: testIdentity, configuration: config), log, origin)
    }

    func ref(_ origin: HubOrigin) -> PushConfirmRef {
        PushConfirmRef(origin: origin, id: "ntf_k3v7q2m9x4b8c1d5", device: "dAlice-iPhone-000001", cap: Self.cap,
                       module: "vault")
    }

    // MARK: The push

    func sealed(_ payload: PushPayload, entry: PushDeviceEntry) throws -> [String: String] {
        ["r": entry.deviceID, "s": try PushSeal.seal(payload, key: entry.sealKey, bundle: "com.devxpro.familyhub",
                                                     device: entry.deviceID)]
    }

    @Test func aConfirmationPushOpensToItsReferenceAndNeedsItsCapabilityAndAPI() throws {
        let origin = try #require(HubOrigin("https://hub.example.com"))
        let entry = try #require(PushDeviceEntry(deviceID: "dAlice-iPhone-000001", origin: origin,
                                                 personID: "per_alice", platform: .ios,
                                                 sealKey: PushDeviceEntry.randomBytes(32)))
        let opener = PushOpener(store: InMemoryPushKeyStore([entry]), bundle: "com.devxpro.familyhub")
        let good = PushPayload(hub: origin.string, kind: .confirm, id: "ntf_k3v7q2m9x4b8c1d5", module: "vault",
                               moduleName: "Vault", title: "Log in to example.com?", t0: 1_800_000_000_000,
                               exp: 1_800_000_120_000, cap: Self.cap, api: origin.string + "/api/notify/public/v1",
                               code: "4821")
        let opened = try opener.open(try sealed(good, entry: entry))
        let ref = try #require(opened.confirm)
        #expect(opened.call == nil && opened.payload.code == "4821")
        #expect(ref == PushConfirmRef(origin: origin, id: good.id, device: entry.deviceID, cap: Self.cap,
                                      module: "vault", exp: Date(timeIntervalSince1970: 1_800_000_120)))
        #expect(!ref.description.contains(Self.cap))

        var wrongAPI = good
        wrongAPI.api = "https://evil.example.com/api/notify/public/v1"
        #expect(throws: PushOpenError.wrongAPI) { try opener.open(try sealed(wrongAPI, entry: entry)) }
        var noCap = good
        noCap.cap = nil
        #expect(throws: PushOpenError.badCall) { try opener.open(try sealed(noCap, entry: entry)) }
        var noModule = good
        noModule.module = nil
        #expect(throws: PushOpenError.badCall) { try opener.open(try sealed(noModule, entry: entry)) }
    }

    // MARK: The public routes

    @Test func theDocumentIsFetchedWithTheCapability() async throws {
        let body = #"{"state":"open","hub":"https://hub.example.com","id":"ntf_k3v7q2m9x4b8c1d5","module":"vault","module_name":"Vault","item":{"id":"vault:lr_7","acc":"acc_a","person":"per_b","kind":"confirm","title":"Send?","code":"4821","requires":"any","created_at":"2027-01-15T08:00:00Z","expires_at":"2027-01-15T08:02:00Z"}}"#
        let (c, log, origin) = client { _, _ in .answer(.json(200, body)) }
        let doc = try await c.confirmation(ref(origin))
        let (r, _) = try #require(log.last)
        #expect(r.httpMethod == "GET")
        #expect(r.url?.path(percentEncoded: true) == "/api/notify/public/v1/confirms/ntf_k3v7q2m9x4b8c1d5")
        #expect(r.url?.query == "cap=\(Self.cap)")
        #expect(r.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(doc.isOpen && doc.moduleName == "Vault" && doc.item?.lines == [] && doc.item?.bundle == nil)
        #expect(doc.item?.expiresDate == Date(timeIntervalSince1970: 1_800_000_120))
    }

    @Test func theAnswerIsPostedAndA409OrA410AreOutcomes() async throws {
        let (c, log, origin) = client { r, _ in
            switch r.url?.path.split(separator: "/").dropLast().last {
            case "ntf_decided": .answer(.json(409, #"{"error":"decided","state":"denied"}"#))
            case "ntf_expired": .answer(.json(410, #"{"error":"expired"}"#))
            default: .answer(.noContent)
            }
        }
        let item = ConfirmItem(id: "vault:x", account: "acc_a", person: "per_b", title: "Send?", code: "4821",
                               requires: "any", createdAt: "2027-01-15T08:00:00Z", expiresAt: "2099-01-15T08:02:00Z")
        func request(_ id: String) throws -> ConfirmRequest {
            let r = PushConfirmRef(origin: origin, id: id, device: "dAlice-iPhone-000001", cap: Self.cap, module: "vault")
            return try ConfirmRequest.make(ConfirmDocument(state: "open", hub: origin.string, id: id, module: "vault",
                                                           item: item), ref: r)
        }
        let answer = ConfirmAnswerBody(cap: Self.cap, device: "dAlice-iPhone-000001", decision: .approved,
                                       decidedAt: 1_800_000_042_123, deviceKey: "DsZfSBcO76c880Ox1H834Q",
                                       sig: "c2ln")
        let noRetry = CallRetry(sleep: { _ in })
        #expect(try await ConfirmEngine.send(answer, for: try request("ntf_ok"), api: c, retry: noRetry) == .taken)
        let (r, body) = try #require(log.last)
        #expect(r.httpMethod == "POST")
        #expect(r.url?.path(percentEncoded: true) == "/api/notify/public/v1/confirms/ntf_ok/answer")
        let json = String(decoding: body, as: UTF8.self)
        #expect(json == #"{"cap":"\#(Self.cap)","decided_at":1800000042123,"decision":"approved","device":"dAlice-iPhone-000001","device_key":"DsZfSBcO76c880Ox1H834Q","reason":"","sig":"c2ln"}"#)
        #expect(try await ConfirmEngine.send(answer, for: try request("ntf_decided"), api: c, retry: noRetry)
                == .decided("denied"))
        #expect(try await ConfirmEngine.send(answer, for: try request("ntf_expired"), api: c, retry: noRetry)
                == .expired)
    }

    // MARK: The session

    @Test func thePendingListDecodesAndTheKeysTravelWithTheDevice() throws {
        let list = #"{"confirms":[{"id":"ntf_a","module":"vault","module_name":"Vault","title":"Log in?","lines":["Site: x"],"code":"4821","requires":"device","created_at":"2027-01-15T08:00:00Z","expires_at":"2027-01-15T08:02:00Z","web":false,"receiver":{"name":"Mac (Paseo)","fingerprint":"YWKM KTLR HZN7 PWC2"}}]}"#
        struct Wire: Decodable { let confirms: [PendingConfirm] }
        let pending = try HubJSON.decoder().decode(Wire.self, from: Data(list.utf8)).confirms
        #expect(pending.first?.receiver?.fingerprint == "YWKM KTLR HZN7 PWC2" && pending.first?.lines == ["Site: x"])

        let device = #"{"id":"d1","platform":"ios","name":"iPhone","ring":true,"alerts":true,"keys":{"sign":"B3DF 6SAX B3X2 OPHT","agree":"H3CZ ZIXI XBQF BK27","set_at":"2026-12-10T09:00:00.000Z"}}"#
        let d = try HubJSON.decoder().decode(PushDevice.self, from: Data(device.utf8))
        #expect(d.keys?.sign == "B3DF 6SAX B3X2 OPHT" && d.keys?.setAt != nil)

        var registration = DeviceRegistration(platform: .ios, bundle: "com.devxpro.familyhub", env: .production,
                                              voipToken: nil, alertToken: nil, sealKey: "AAAA", name: "iPhone")
        #expect(!String(decoding: try HubJSON.encoder().encode(registration), as: UTF8.self).contains("keys"))
        registration.keys = DeviceKeysWire(sign: "s", agree: "a", proof: "p")
        #expect(String(decoding: try HubJSON.encoder().encode(registration), as: UTF8.self)
                    .contains(#""keys":{"agree":"a","proof":"p","sign":"s"}"#))
        #expect(!String(decoding: try HubJSON.encoder().encode(registration), as: UTF8.self).contains("confirm_features"))
        registration.confirmFeatures = [ConfirmTrust.feature]
        #expect(String(decoding: try HubJSON.encoder().encode(registration), as: UTF8.self)
                    .contains(#""confirm_features":["trust"]"#))

        let discovery = #"{"name":"Family Hub","version":"1","api_level":1,"gatekeeper":{"native_level":1,"public_url":"https://hub.example.com","rp_id":"hub.example.com","csrf_header":"X-Family-Hub","native_sessions":true,"session_scheme":"Session"},"push":true,"confirm":true}"#
        let doc = try HubJSON.decoder().decode(DiscoveryDocument.self, from: Data(discovery.utf8))
        #expect(doc.confirm)
    }
}
