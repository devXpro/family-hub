import Foundation
@testable import HubKit
import Testing

/// A known byte stream: running past its end throws, so a test that needs more bytes than it was given fails.
final class StreamRandom: RandomSource {
    struct Exhausted: Error {}

    private let bytes: [UInt8]
    private(set) var used = 0

    init(_ bytes: [UInt8]) {
        self.bytes = bytes
    }

    /// The stream from lowercase hex.
    convenience init?(hex: String) {
        let u = Array(hex.utf8)
        guard u.count % 2 == 0 else { return nil }
        var out: [UInt8] = []
        for i in stride(from: 0, to: u.count, by: 2) {
            guard let b = UInt8(String(decoding: u[i..<i + 2], as: UTF8.self), radix: 16) else { return nil }
            out.append(b)
        }
        self.init(out)
    }

    func nextByte() throws -> UInt8 {
        guard used < bytes.count else { throw Exhausted() }
        defer { used += 1 }
        return bytes[used]
    }
}

/// The generator's length rule and algorithm (docs/CONTRACT.md "Confirmations"; Go's `confirm.Generate`).
@Suite("Confirm: the password generator")
struct PasswordGeneratorTests {
    @Test(arguments: [
        (GenerateRule(length: 20, symbols: "basic"), 20),
        (GenerateRule(length: 8, symbols: "basic"), 12),
        (GenerateRule(length: 11, symbols: "none"), 12),
        (GenerateRule(length: 20, symbols: "basic", max: 10), 10),
        (GenerateRule(length: 8, symbols: "basic", max: 9), 9),
        (GenerateRule(length: 8, symbols: "basic", max: 10), 10),
        (GenerateRule(length: 8, symbols: "basic", max: 11), 11),
        (GenerateRule(length: 8, symbols: "none", max: 8), 8),
        (GenerateRule(length: 8, symbols: "basic", max: 12), 12),
        (GenerateRule(length: 8, symbols: "basic", max: 30), 12),
        (GenerateRule(length: 20, symbols: "none", max: 16), 16),
        (GenerateRule(length: 20, symbols: "extended", min: 30), 30),
        (GenerateRule(length: 64, symbols: "basic"), 64),
        (GenerateRule(length: 40, symbols: "basic", min: 12, max: 32), 32),
        (GenerateRule(length: 8, symbols: "basic", min: 4, max: 12), 12),
    ])
    func theLengthIsTheAskedOneWithinTheFloorAndTheSite(rule: GenerateRule, want: Int) throws {
        #expect(try PasswordGenerator.length(rule) == want)
    }

    @Test(arguments: [
        GenerateRule(length: 20, symbols: "basic", min: 40, max: 30),
        GenerateRule(length: 8, symbols: "none", min: 12, max: 10),
        GenerateRule(length: 20, symbols: "basic", max: 7),
        GenerateRule(length: 20, symbols: "basic", min: 65),
    ])
    func aRuleThatLeavesNoLengthIsRules(rule: GenerateRule) {
        #expect(throws: PasswordGeneratorError.rules) { try PasswordGenerator.length(rule) }
        #expect(throws: PasswordGeneratorError.rules) {
            try PasswordGenerator.generate(rule, random: SystemRandomSource(), match: nil)
        }
    }

    @Test func anUnknownSymbolSetIsRules() {
        #expect(throws: PasswordGeneratorError.rules) {
            try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "emoji"), random: SystemRandomSource(),
                                           match: nil)
        }
    }

    /// The item's rules are the mint's check, not the generator's: as Go's `GenerateLength`, a length outside 8–64 is
    /// only clamped here, and `ConfirmMint.allows` refuses such an item before.
    @Test func whatTheItemMayNotCarryIsTheMintsCheck() throws {
        #expect(try PasswordGenerator.length(GenerateRule(length: 70, symbols: "basic")) == 64)
        #expect(try PasswordGenerator.length(GenerateRule(length: 7, symbols: "basic")) == 12)
        for bad in [GenerateRule(length: 7, symbols: "basic"), GenerateRule(length: 65, symbols: "basic"),
                    GenerateRule(length: 20, symbols: "emoji"), GenerateRule(length: 20, symbols: "basic", max: 65),
                    GenerateRule(length: 20, symbols: "basic", maxConsecutive: 10),
                    GenerateRule(length: 20, symbols: "basic", min: 20, max: 16),
                    GenerateRule(length: 20, symbols: "basic", pattern: "é"),
                    GenerateRule(length: 20, symbols: "basic", pattern: String(repeating: "a", count: 513))] {
            #expect(!bad.isValid, "\(bad)")
        }
    }

    @Test func basicPutsADashAtEverySeventhPlaceButTheLast() throws {
        for n in [12, 14, 20, 21, 64] {
            let v = try PasswordGenerator.generate(GenerateRule(length: n, symbols: "basic"),
                                                   random: SystemRandomSource(), match: nil)
            let u = Array(v.utf8)
            #expect(u.count == n)
            for i in 0..<n {
                #expect((u[i] == UInt8(ascii: "-")) == (i % 7 == 6 && i != n - 1), "n \(n), index \(i): \(v)")
            }
        }
        // `abcdef-GHijkl-mn0pqr`: dashes at 6 and 13.
        let v = Array(try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "basic"),
                                                     random: SystemRandomSource(), match: nil).utf8)
        #expect(v.indices.filter { v[$0] == UInt8(ascii: "-") } == [6, 13])
    }

    @Test func everyValueHoldsTheClassesAndOnlyItsAlphabet() throws {
        let letters = Set(PasswordGenerator.lower + PasswordGenerator.upper + PasswordGenerator.digit)
        for symbols in ["none", "basic", "extended"] {
            for _ in 0..<200 {
                let v = Array(try PasswordGenerator.generate(GenerateRule(length: 12, symbols: symbols),
                                                             random: SystemRandomSource(), match: nil).utf8)
                #expect(PasswordGenerator.holdsClasses(v, symbol: symbols == "extended"))
                let allowed = symbols == "extended" ? letters.union(PasswordGenerator.symbol)
                    : symbols == "basic" ? letters.union([UInt8(ascii: "-")]) : letters
                #expect(v.allSatisfy(allowed.contains))
            }
        }
    }

    /// A stream of one candidate, byte by byte: the first character comes from the first byte under 248.
    @Test func bytesAtTheTopAreSkippedWithoutBias() throws {
        // 62 characters: bytes 248…255 are skipped; 0 → "a", 26 → "A", 52 → "0", 61 → "9", 62 → "a" again.
        let picks: [UInt8] = [248, 255, 0, 26, 52, 61, 62, 1, 27, 53, 2, 28, 54, 3]
        let random = StreamRandom(picks)
        let v = try PasswordGenerator.generate(GenerateRule(length: 12, symbols: "none"), random: random, match: nil)
        #expect(v == "aA09abB1cC2d")
        #expect(random.used == picks.count)
        // 75 characters: bytes 225 and above are skipped.
        #expect(try PasswordGenerator.pick(75, StreamRandom([225, 250, 224])) == 224 % 75)
    }

    @Test func aCandidateWithoutADigitIsRejectedAndTheNextTaken() throws {
        // First candidate: twelve lowercase letters (no upper, no digit), then a good one.
        let first = [UInt8](repeating: 0, count: 12)
        let second: [UInt8] = [0, 26, 52, 1, 27, 53, 2, 28, 54, 3, 29, 55]
        let random = StreamRandom(first + second)
        let v = try PasswordGenerator.generate(GenerateRule(length: 12, symbols: "none"), random: random, match: nil)
        #expect(v == "aA0bB1cC2dD3")
        #expect(random.used == 24)
    }

    @Test func aRunLongerThanAllowedIsRejected() throws {
        // "aaA0…" has a run of 2: refused with max_consecutive 1, taken with 2.
        let run: [UInt8] = [0, 0, 26, 52, 1, 27, 53, 2, 28, 54, 3, 29]
        let next: [UInt8] = [0, 26, 52, 1, 27, 53, 2, 28, 54, 3, 29, 55]
        let one = StreamRandom(run + next)
        #expect(try PasswordGenerator.generate(GenerateRule(length: 12, symbols: "none", maxConsecutive: 1),
                                               random: one, match: nil) == "aA0bB1cC2dD3")
        let two = StreamRandom(run)
        #expect(try PasswordGenerator.generate(GenerateRule(length: 12, symbols: "none", maxConsecutive: 2),
                                               random: two, match: nil) == "aaA0bB1cC2dD")
        for _ in 0..<100 {
            let v = Array(try PasswordGenerator.generate(GenerateRule(length: 30, symbols: "none", maxConsecutive: 1),
                                                         random: SystemRandomSource(), match: nil).utf8)
            #expect(zip(v, v.dropFirst()).allSatisfy { $0 != $1 })
        }
    }

    @Test func thePatternFiltersTheWholeValue() throws {
        let match = try #require(PasswordGenerator.matcher("[a-z]{3}.*"))
        #expect(match("abcD"))
        #expect(!match("AbcD"))
        // Anchored to the whole value.
        let digits = try #require(PasswordGenerator.matcher("[0-9a-zA-Z]{12}"))
        #expect(!digits("abcdefghijkl1"))
        for _ in 0..<20 {
            let v = try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "basic", pattern: "[a-z]{3}.*"),
                                                   random: SystemRandomSource(), match: match)
            let lowercase = v.prefix(3).allSatisfy { $0.isLowercase }
            #expect(lowercase, "\(v)")
        }
        // A pattern nothing meets: rules after the tries. A rule without a pattern never calls the check.
        #expect(throws: PasswordGeneratorError.rules) {
            try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "basic", pattern: "x"),
                                           random: SystemRandomSource(), match: { _ in false })
        }
        _ = try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "basic"), random: SystemRandomSource(),
                                           match: { _ in false })
        // A pattern ICU cannot compile is ignored; none is no filter.
        #expect(PasswordGenerator.matcher("[a-") == nil)
        #expect(PasswordGenerator.matcher("") == nil)
    }

    /// A page's pattern can make the regex engine backtrack for ages: past the deadline a running match stops (no
    /// match), and the generator gives up with `rules` instead of checking more candidates.
    @Test func thePatternCheckIsBoundedByTime() throws {
        let past = ContinuousClock.now
        let catastrophic = "(([A-Za-z0-9-])+)+!"
        let soon = ContinuousClock.now.advanced(by: .milliseconds(50))
        let stopped = try #require(PasswordGenerator.matcher(catastrophic, deadline: soon))
        let start = ContinuousClock.now
        #expect(!stopped(String(repeating: "aB3", count: 21)))
        #expect(ContinuousClock.now - start < .seconds(2))
        // A deadline that passed: rules at the first pattern check; without a pattern the deadline does not matter.
        let rule = GenerateRule(length: 20, symbols: "basic", pattern: "[a-z].*")
        #expect(throws: PasswordGeneratorError.rules) {
            try PasswordGenerator.generate(rule, random: SystemRandomSource(),
                                           match: PasswordGenerator.matcher(rule.pattern, deadline: past),
                                           deadline: past)
        }
        _ = try PasswordGenerator.generate(GenerateRule(length: 20, symbols: "basic"), random: SystemRandomSource(),
                                           match: nil, deadline: past)
        // Before the deadline a match is a match.
        let later = ContinuousClock.now.advanced(by: .seconds(60))
        let open = try #require(PasswordGenerator.matcher("[a-z].*", deadline: later))
        #expect(open("abc"))
    }

    @Test func aStreamThatRunsOutIsRandomNotAValue() {
        #expect(throws: PasswordGeneratorError.random) {
            try PasswordGenerator.generate(GenerateRule(length: 12, symbols: "none"), random: StreamRandom([0, 1]),
                                           match: nil)
        }
    }

    @Test func theSystemSourceGivesDifferentValues() throws {
        let rule = GenerateRule(length: 20, symbols: "basic")
        let source = SystemRandomSource()
        let values = try (0..<50).map { _ in try PasswordGenerator.generate(rule, random: source, match: nil) }
        #expect(Set(values).count == 50)
    }
}
