import Foundation
import LocalAuthentication

/// The gate before every use of an app-held key: the device owner proves they are there. `DeviceOwnerVerifier` is
/// the real one (Face ID, Touch ID or the passcode); tests inject a fake.
public protocol UserVerifier: Sendable {
    /// Asks the device owner to authenticate, showing `reason` (localized by the app). Returns only when they did;
    /// throws `PasskeyError.cancelled`, `.userVerificationFailed` or `.userVerificationUnavailable` otherwise.
    func verifyUser(reason: String) async throws(PasskeyError)
}

/// Device-owner authentication through LocalAuthentication (`.deviceOwnerAuthentication`: biometrics, falling back to
/// the passcode). Every call is a new prompt: a fresh `LAContext`, so an earlier match is never reused.
public struct DeviceOwnerVerifier: UserVerifier {
    public init() {}

    public func verifyUser(reason: String) async throws(PasskeyError) {
        guard !reason.isEmpty else { throw .userVerificationFailed } // LocalAuthentication refuses an empty reason
        let context = LAContext()
        do {
            guard try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) else {
                throw PasskeyError.userVerificationFailed
            }
        } catch let error as PasskeyError {
            throw error
        } catch let error as LAError {
            throw Self.passkeyError(error.code)
        } catch {
            throw .userVerificationFailed
        }
    }

    static func passkeyError(_ code: LAError.Code) -> PasskeyError {
        switch code {
        case .userCancel, .appCancel, .systemCancel, .userFallback:
            .cancelled
        case .passcodeNotSet, .notInteractive:
            .userVerificationUnavailable
        default:
            .userVerificationFailed
        }
    }
}
