import Foundation
import Security

// Fields sealed to the device stay sealed (docs/CONTRACT.md, "Sealed to the device"): whether a form's field is
// `seal: device` is the hub's word at every read of the form. So the first time this iPhone sees such a field it
// remembers it, per hub, module, form and field key; a later read where that field is gone, is no longer `sealed`, or
// is sealed anywhere else (to the module, to a key the hub picked) is a weakened form, and the app draws nothing and
// sends nothing for it. A hub or a module release can then no longer make the app send a typed password somewhere
// else under the same form.

/// The fields of one form this iPhone has seen sealed to the device.
public protocol FormSealPinStore: Sendable {
    /// The field keys seen sealed to the device in a module's form on a hub.
    func fields(origin: HubOrigin, module: String, form: String) throws -> Set<String>
    /// Remembers field keys as sealed to the device; keys already remembered stay as they are.
    func add(origin: HubOrigin, module: String, form: String, fields: Set<String>) throws
    /// Forgets every form of one hub (signing out of it, removing it).
    func deleteAll(origin: HubOrigin)
}

extension ModuleForm {
    /// The keys of `pinned` (fields once sealed to the device) that this form no longer seals to the device: the field
    /// is gone, is not `sealed`, or has another `seal`. In byte order; empty when the form keeps them all.
    public func weakened(_ pinned: Set<String>) -> [String] {
        pinned.subtracting(deviceFieldKeys).sorted { $0.utf8.lexicographicallyPrecedes($1.utf8) }
    }

    /// The keys of this form's fields sealed to the device.
    public var deviceFieldKeys: Set<String> { Set(fields.filter(\.sealsToDevice).map(\.key)) }

    /// The keys of this form's `pins: receiver` fields.
    public var pinsFieldKeys: Set<String> { Set(fields.filter(\.pinsReceiver).map(\.key)) }
}

/// The remembered fields in the Keychain of this device only: one generic password per field, service
/// `com.devxpro.familyhub.form-seals`, account the hub, module, form and field key one per line (none of them can hold
/// a line break), no data, `WhenUnlockedThisDeviceOnly`. Added, never replaced.
public struct KeychainFormSealPinStore: FormSealPinStore {
    public static let defaultService = "com.devxpro.familyhub.form-seals"
    /// The same store, under its own service, remembers a form's `pins: receiver` fields (docs/CONTRACT.md "Pairing a
    /// receiver"): a later read of the form without them is refused (`ModuleForm.pinsFieldKeys`).
    public static let pinsService = "com.devxpro.familyhub.form-pins"
    /// The same store, under its own service, remembers per hub and module which fields sealed to the device were ever
    /// drawn, and ever drawn masked (the sealed prefill's masking: a value filled from a bundle is drawn in clear only
    /// when no read ever drew its key masked). Its "form" is `seen` or `masked`.
    public static let masksService = "com.devxpro.familyhub.form-masks"
    public let service: String

    public init(service: String = defaultService) {
        self.service = service
    }

    private var base: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecUseDataProtectionKeychain as String: true]
    }

    static func prefix(origin: HubOrigin, module: String, form: String) -> String {
        "\(origin.string)\n\(module)\n\(form)\n"
    }

    public func fields(origin: HubOrigin, module: String, form: String) throws -> Set<String> {
        let prefix = Self.prefix(origin: origin, module: module, form: form)
        return Set(try accounts().compactMap { account in
            guard account.hasPrefix(prefix) else { return nil }
            let key = String(account.dropFirst(prefix.count))
            return key.isEmpty || key.contains("\n") ? nil : key
        })
    }

    public func add(origin: HubOrigin, module: String, form: String, fields: Set<String>) throws {
        let prefix = Self.prefix(origin: origin, module: module, form: form)
        for key in fields.sorted() {
            var q = base
            q[kSecAttrAccount as String] = prefix + key
            q[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
            q[kSecAttrSynchronizable as String] = false
            let status = SecItemAdd(q as CFDictionary, nil)
            guard status == errSecSuccess || status == errSecDuplicateItem else { throw KeychainError(status: status) }
        }
    }

    public func deleteAll(origin: HubOrigin) {
        let prefix = "\(origin.string)\n"
        for account in ((try? accounts()) ?? []) where account.hasPrefix(prefix) {
            var q = base
            q[kSecAttrAccount as String] = account
            SecItemDelete(q as CFDictionary)
        }
    }

    private func accounts() throws -> [String] {
        var q = base
        q[kSecReturnAttributes as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitAll
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
        return (result as? [[String: Any]] ?? []).compactMap { $0[kSecAttrAccount as String] as? String }
    }
}

/// Remembered fields in memory: tests and fake hubs.
public final class InMemoryFormSealPinStore: FormSealPinStore, @unchecked Sendable {
    private let lock = NSLock()
    private var all: Set<String> = []

    public init() {}

    public func fields(origin: HubOrigin, module: String, form: String) throws -> Set<String> {
        let prefix = KeychainFormSealPinStore.prefix(origin: origin, module: module, form: form)
        return lock.withLock { Set(all.filter { $0.hasPrefix(prefix) }.map { String($0.dropFirst(prefix.count)) }) }
    }

    public func add(origin: HubOrigin, module: String, form: String, fields: Set<String>) throws {
        let prefix = KeychainFormSealPinStore.prefix(origin: origin, module: module, form: form)
        lock.withLock { all.formUnion(fields.map { prefix + $0 }) }
    }

    public func deleteAll(origin: HubOrigin) {
        let prefix = "\(origin.string)\n"
        lock.withLock { all = all.filter { !$0.hasPrefix(prefix) } }
    }
}
