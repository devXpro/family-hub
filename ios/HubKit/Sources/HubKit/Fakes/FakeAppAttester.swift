import Foundation
import Synchronization

/// An `AppAttester` for tests, previews and `FakeHub`: no Apple service, no Secure Enclave. Its "attestation" is not
/// cryptographic: it is `FakeAppAttester.prefix`, the key's 32 bytes and the client data hash, which `FakeHub` checks
/// the way the real hub checks the real object (the key id, and the binding to the code, the verifier and the hub).
///
/// Like Apple's service it attests a key only once.
public final class FakeAppAttester: AppAttester {
    /// What a call does.
    public enum Behavior: Sendable, Hashable {
        /// Everything works.
        case works
        /// `generateKey()` throws `AppAttestError.failed`.
        case failsToGenerate
        /// `attestKey(_:clientDataHash:)` throws `AppAttestError.failed`.
        case failsToAttest
        /// `attestKey(_:clientDataHash:)` answers an object the hub refuses.
        case attestsGarbage
    }

    /// The start of every fake attestation object.
    public static let prefix = Data("fake-app-attestation-v1\n".utf8)

    private struct State {
        var behavior: Behavior
        var keys: [String] = []
        var attested: [String] = []
        var hashes: [Data] = []
    }

    public let isSupported: Bool
    private let state: Mutex<State>

    public init(supported: Bool = true, behavior: Behavior = .works) {
        isSupported = supported
        state = Mutex(State(behavior: behavior))
    }

    /// What the next calls do.
    public var behavior: Behavior {
        get { state.withLock { $0.behavior } }
        set { state.withLock { $0.behavior = newValue } }
    }

    /// The keys made, in order (Apple's base64).
    public var keys: [String] { state.withLock { $0.keys } }
    /// The client data hashes attested, in order.
    public var hashes: [Data] { state.withLock { $0.hashes } }

    public func generateKey() async throws -> String {
        try state.withLock { state in
            if state.behavior == .failsToGenerate { throw AppAttestError.failed }
            let key = Data((0..<32).map { _ in UInt8.random(in: .min ... .max) }).base64EncodedString()
            state.keys.append(key)
            return key
        }
    }

    public func attestKey(_ keyID: String, clientDataHash: Data) async throws -> Data {
        try state.withLock { state in
            guard state.behavior != .failsToAttest, state.keys.contains(keyID), !state.attested.contains(keyID),
                  clientDataHash.count == 32
            else { throw AppAttestError.failed }
            state.attested.append(keyID)
            state.hashes.append(clientDataHash)
            if state.behavior == .attestsGarbage { return Data("garbage".utf8) }
            return Self.object(keyID: keyID, clientDataHash: clientDataHash)
        }
    }

    /// The fake object for `keyID` (Apple's base64) and `clientDataHash`.
    static func object(keyID: String, clientDataHash: Data) -> Data {
        prefix + (Data(base64Encoded: keyID) ?? Data()) + clientDataHash
    }
}
