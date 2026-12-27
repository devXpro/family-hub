import Foundation
import Security

// The phone's password generator for a mint (docs/CONTRACT.md "Confirmations", Go's `confirm.Generate`), byte for
// byte as Go makes it from the same random stream: `docs/snippets/generate-vector.json` proves it. Every character
// is drawn uniformly (rejection sampling, no modulo bias); the site's constraints and the class check only reject
// whole candidates, so a lying module or hub can shorten a value down to the floor, never choose it.

/// Where the generator's random bytes come from, one at a time.
public protocol RandomSource: AnyObject {
    func nextByte() throws -> UInt8
}

/// `SecRandomCopyBytes` through a small buffer; every byte is overwritten once it is handed out.
public final class SystemRandomSource: RandomSource {
    private var buffer = [UInt8](repeating: 0, count: 64)
    private var index = 64

    public init() {}

    public func nextByte() throws -> UInt8 {
        if index == buffer.count {
            let status = buffer.withUnsafeMutableBytes { SecRandomCopyBytes(kSecRandomDefault, $0.count, $0.baseAddress!) }
            guard status == errSecSuccess else { throw PasswordGeneratorError.random }
            index = 0
        }
        defer {
            buffer[index] = 0
            index += 1
        }
        return buffer[index]
    }
}

/// Why no value was made.
public enum PasswordGeneratorError: Error, Sendable, Hashable {
    /// The rule cannot be met: the floor, `min` and `max` leave no length, the symbol set is unknown, or no candidate
    /// passed in `GenerateRule.maxTries` (the phone's `failed`/`rules`).
    case rules
    /// The random source failed.
    case random
}

/// Go's `GenerateLength` and `Generate`.
public enum PasswordGenerator {
    static let lower = Array("abcdefghijklmnopqrstuvwxyz".utf8)
    static let upper = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ".utf8)
    static let digit = Array("0123456789".utf8)
    static let symbol = Array("!#$%&*+-=?@^_".utf8)
    static let dash = UInt8(ascii: "-")

    /// How long the value will be: the length asked for, raised to the floor (12, or the site's `max` when it is
    /// lower, never under 8: `max(8, min(12, max))`) and the site's `min`, capped at the site's `max` (else 64).
    /// `rules` when nothing is left. Whether the rule is one an item may carry is the mint's check
    /// (`ConfirmMint.allows`), as in Go.
    public static func length(_ r: GenerateRule) throws(PasswordGeneratorError) -> Int {
        let floor = r.max > 0 ? Swift.max(GenerateRule.minLength, Swift.min(GenerateRule.floor, r.max))
            : GenerateRule.floor
        let lo = Swift.max(floor, r.min)
        let hi = r.max > 0 ? r.max : GenerateRule.maxLength
        guard lo <= hi else { throw .rules }
        return Swift.min(Swift.max(r.length, lo), hi)
    }

    /// A value under `r` from `random`: up to `GenerateRule.maxTries` uniformly random candidates of `length(r)`
    /// characters (`basic` puts a dash at every seventh place but the last), the first that holds a lower, an upper
    /// and a digit (and a symbol for `extended`), no run longer than `maxConsecutive`, and passes `match` (the
    /// pattern, when the rule has one; nil: none). An unknown symbol set is `rules`. With a `deadline`, a candidate
    /// that still needs the pattern check once it has passed is `rules` too: a page's pattern can make the regex engine
    /// backtrack for a very long time, and the phone must not hang (give `matcher` the same deadline).
    public static func generate(_ r: GenerateRule, random: any RandomSource, match: ((String) -> Bool)?,
                                deadline: ContinuousClock.Instant? = nil) throws(PasswordGeneratorError) -> String {
        let n = try length(r)
        let basic = r.symbols == GenerateRule.Symbols.basic
        let extended = r.symbols == GenerateRule.Symbols.extended
        guard basic || extended || r.symbols == GenerateRule.Symbols.none else { throw .rules }
        let alphabet = extended ? lower + upper + digit + symbol : lower + upper + digit
        var c = [UInt8](repeating: 0, count: n)
        defer { _ = c.withUnsafeMutableBytes { $0.initializeMemory(as: UInt8.self, repeating: 0) } }
        for _ in 0..<GenerateRule.maxTries {
            for i in 0..<n {
                if basic, i % 7 == 6, i != n - 1 {
                    c[i] = dash
                } else {
                    c[i] = alphabet[try pick(alphabet.count, random)]
                }
            }
            guard holdsClasses(c, symbol: extended), runs(c, atMost: r.maxConsecutive) else { continue }
            let value = String(decoding: c, as: UTF8.self)
            if !r.pattern.isEmpty, let match {
                if let deadline, ContinuousClock.now >= deadline { throw .rules }
                guard match(value) else { continue }
            }
            return value
        }
        throw .rules
    }

    /// The site's pattern as the phone checks it: `NSRegularExpression` of `^(?:pattern)$` over the whole value. Nil
    /// for no pattern, and for one ICU cannot compile (the receiver's check at fill is authoritative). With a
    /// `deadline`, a match still running then is stopped (ICU reports progress during a long match) and counts as no
    /// match; `generate` with the same deadline then ends in `rules`.
    public static func matcher(_ pattern: String,
                               deadline: ContinuousClock.Instant? = nil) -> (@Sendable (String) -> Bool)? {
        guard !pattern.isEmpty, let re = try? NSRegularExpression(pattern: "^(?:" + pattern + ")$") else { return nil }
        return { s in
            let whole = NSRange(s.startIndex..., in: s)
            var matched = false
            re.enumerateMatches(in: s, options: [.reportProgress], range: whole) { result, _, stop in
                if let result, result.range == whole {
                    matched = true
                    stop.pointee = true
                } else if let deadline, ContinuousClock.now >= deadline {
                    stop.pointee = true
                }
            }
            return matched
        }
    }

    /// A uniform index below `k`: bytes of `256 - 256 mod k` and above are skipped.
    static func pick(_ k: Int, _ random: any RandomSource) throws(PasswordGeneratorError) -> Int {
        let limit = 256 - 256 % k
        while true {
            let b: UInt8
            do {
                b = try random.nextByte()
            } catch {
                throw .random
            }
            if Int(b) < limit { return Int(b) % k }
        }
    }

    static func holdsClasses(_ c: [UInt8], symbol: Bool) -> Bool {
        c.contains { lower.contains($0) } && c.contains { upper.contains($0) } && c.contains { digit.contains($0) }
            && (!symbol || c.contains { Self.symbol.contains($0) })
    }

    /// No run of one character is longer than `max` (0: no limit).
    static func runs(_ c: [UInt8], atMost max: Int) -> Bool {
        guard max > 0 else { return true }
        var run = 0
        for i in c.indices {
            run = i > 0 && c[i] == c[i - 1] ? run + 1 : 1
            if run > max { return false }
        }
        return true
    }
}
