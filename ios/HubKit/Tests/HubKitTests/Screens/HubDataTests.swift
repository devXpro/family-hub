import Foundation
import Testing
@testable import HubKit

/// What `HubData` promises the screens: a read changes a screen once, an older word never wins, a failure takes nothing
/// away. The hub here is a script: each read answers when the test lets it.
@MainActor
@Suite("Screens: the data")
struct HubDataTests {
    /// A hub that answers when it is told to.
    @MainActor
    final class Script {
        var asked: [String] = []
        /// For each call, whether it may ask the person to sign in again.
        var mayAsk: [Bool] = []
        private var waiting: [String: [CheckedContinuation<any Sendable, any Error>]] = [:]
        var changes: [HubData.Change] = []
        var kept = HubSnapshot(origin: HubOrigin("https://hub.example.org")!, personID: "per_alice")
        var start: HubSnapshot?

        /// A read of this hub named `key`.
        func read(_ key: String, _ change: (inout HubRead<String>) -> Void = { _ in }) -> HubRead<String> {
            HubRead<String>(key) { _ in try await self.ask(key) as? String ?? "" }.with(change)
        }

        func ask(_ key: String) async throws -> any Sendable {
            asked.append(key)
            return try await withCheckedThrowingContinuation { waiting[key, default: []].append($0) }
        }

        /// Answers the oldest question of `key`, after it was asked.
        func answer(_ key: String, _ value: String) async {
            await next(key)?.resume(returning: value)
            await settle()
        }

        func refuse(_ key: String, _ code: HubErrorCode) async {
            await next(key)?.resume(throwing: HubError(code: code))
            await settle()
        }

        private func next(_ key: String) async -> CheckedContinuation<any Sendable, any Error>? {
            for _ in 0..<200 where waiting[key]?.isEmpty ?? true { await Task.yield() }
            guard waiting[key]?.isEmpty == false else {
                Issue.record("\(key) was never asked")
                return nil
            }
            return waiting[key]?.removeFirst()
        }

        /// Lets everything that can run do so.
        func settle() async { for _ in 0..<50 { await Task.yield() } }

        func data() -> HubData {
            HubData(host: HubData.Host(
                call: { asks, body in
                    self.mayAsk.append(asks)
                    return try await body(FakeHub())
                },
                snapshot: { self.start },
                keep: { change in change(&self.kept) },
                show: { change, apply in
                    self.changes.append(change)
                    apply()
                }))
        }
    }

    @Test("a screen is drawn when all of it is known, in one change")
    func oneChange() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a"), b = hub.read("b"), c = hub.read("c")
        // `c` comes out of `a`'s answer.
        let screen = Screen("s") { known, need in
            need(a)
            need(b)
            if known[a] == "more" { need(c) }
        }
        let refresh = Task { await data.refresh(screen) }
        await hub.answer("b", "B")
        #expect(data[b] == nil, "nothing is shown before all of it is there")
        await hub.answer("a", "more")
        #expect(data[a] == nil)
        #expect(!data.isWhole(screen))
        await hub.answer("c", "C")
        _ = await refresh.value
        #expect(data.isWhole(screen))
        #expect([data[a], data[b], data[c]] == ["more", "B", "C"])
        #expect(hub.changes == [HubData.Change(screen: "s", keys: ["a", "b", "c"], isFirst: true)])
    }

    @Test("numbers that move by themselves change in place, unless something else comes with them")
    func inPlace() async {
        let hub = Script(), data = hub.data()
        let number = hub.read("n") { $0.inPlace = true }, row = hub.read("r")
        let page = Screen("page") { _, need in
            need(number)
            need(row)
        }
        let now = Screen("now") { _, need in need(number) }
        for (screen, n, r) in [(page, "1", "A"), (now, "2", nil), (page, "3", "B"), (page, "4", "B")] as [(Screen, String, String?)] {
            let refresh = Task { await data.refresh(screen, maxAge: .zero) }
            await hub.answer("n", n)
            if let r { await hub.answer("r", r) }
            _ = await refresh.value
        }
        #expect(hub.changes.map(\.inPlace) == [false, true, false, true])
    }

    @Test("the same answers again change nothing; a new one changes it once more")
    func again() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a"), b = hub.read("b")
        let screen = Screen("s") { _, need in
            need(a)
            need(b)
        }
        for (first, second) in [("1", "2"), ("1", "2"), ("1", "3")] {
            let refresh = Task { await data.refresh(screen, maxAge: .zero) }
            await hub.answer("a", first)
            await hub.answer("b", second)
            _ = await refresh.value
        }
        #expect(hub.changes.map(\.keys) == [["a", "b"], ["b"]])
        #expect(hub.changes.map(\.isFirst) == [true, false])
    }

    @Test("two screens share the read on its way, and a fresh answer is not asked for again")
    func shares() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a"), b = hub.read("b")
        let one = Screen("one") { _, need in need(a) }
        let two = Screen("two") { _, need in
            need(a)
            need(b)
        }
        let first = Task { await data.refresh(one) }, second = Task { await data.refresh(two) }
        await hub.answer("b", "B")
        await hub.answer("a", "A")
        _ = await (first.value, second.value)
        #expect(hub.asked.filter { $0 == "a" }.count == 1)
        _ = await data.refresh(one)
        #expect(hub.asked.filter { $0 == "a" }.count == 1, "asked less than 10 s ago")
        let forced = Task { await data.refresh(one, maxAge: .zero) }
        await hub.answer("a", "A2")
        _ = await forced.value
        #expect(data[a] == "A2")
    }

    @Test("an answer asked for before the person changed it here is dropped")
    func olderWord() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a")
        let screen = Screen("s") { _, need in need(a) }
        data.set(a, "off")
        let refresh = Task { await data.refresh(screen, maxAge: .zero) }
        await hub.settle()
        // The switch flips while the read is on its way.
        data.change(a) { $0 = "on" }
        await hub.answer("a", "off")
        _ = await refresh.value
        #expect(data[a] == "on")
    }

    @Test("a failure takes nothing away, unless the read says so")
    func failures() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a"), b = hub.read("b") { $0.forgets = true }
        let screen = Screen("s") { _, need in
            need.main(a)
            need(b)
        }
        data.set(a, "A")
        data.set(b, "B")
        hub.changes = []
        let offline = Task { await data.refresh(screen, maxAge: .zero) }
        await hub.refuse("a", .offline)
        await hub.refuse("b", .offline)
        #expect(await offline.value.count == 2, "the caller hears of them")
        #expect([data[a], data[b]] == ["A", "B"])
        #expect(hub.changes.isEmpty)
        let refused = Task { await data.refresh(screen, maxAge: .zero) }
        await hub.refuse("a", .forbidden)
        await hub.refuse("b", .forbidden)
        _ = await refused.value
        #expect(data[a] == "A")
        #expect(data[b] == nil)
        #expect((data.failure(b) as? HubError)?.code == .forbidden)
        #expect(data.failure(of: screen) == nil, "its main need is still known")
    }

    @Test("a screen whose main need failed with nothing known is its error, and whole again after a good read")
    func mainFails() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a")
        let screen = Screen("s") { _, need in need.main(a) }
        let first = Task { await data.refresh(screen) }
        await hub.refuse("a", .internal)
        _ = await first.value
        #expect((data.failure(of: screen) as? HubError)?.code == .internal)
        let second = Task { await data.refresh(screen) }
        await hub.answer("a", "A")
        _ = await second.value
        #expect(data.failure(of: screen) == nil)
        #expect(data[a] == "A")
    }

    @Test("«none» is an answer, kept on disk as one")
    func none() async {
        let hub = Script()
        let a = hub.read("a") {
            $0.hasNone = { $0.code == .notFound }
            $0.restore = { $0.serviceDetails["a"] }
            $0.keep = { $0.serviceDetails["a"] = $1 }
        }
        let screen = Screen("s") { _, need in need(a) }
        let data = hub.data()
        let refresh = Task { await data.refresh(screen) }
        await hub.refuse("a", .notFound)
        _ = await refresh.value
        #expect(data.isWhole(screen))
        #expect(data.isAnswered(a))
        #expect(hub.kept.none == ["a"])
        // The next launch.
        hub.start = hub.kept
        let next = hub.data()
        #expect(next.isWhole(screen), "the first frame does not wait for what the hub has none of")
        let again = Task { await next.refresh(screen) }
        await hub.answer("a", "A")
        _ = await again.value
        #expect(next[a] == "A")
        #expect(hub.kept.none == [])
        #expect(hub.kept.serviceDetails["a"] == "A")
    }

    @Test("a slow part that only explains holds nothing back, the first time and later; it comes in when it is there")
    func patience() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a"), slow = hub.read("slow") { $0.patience = .milliseconds(30) }
        let screen = Screen("s") { _, need in
            need(a)
            need(slow)
        }
        for (i, value) in ["A", "B"].enumerated() {
            let refresh = Task { await data.refresh(screen, maxAge: .zero) }
            await hub.answer("a", value)
            _ = await refresh.value
            #expect(data.isWhole(screen))
            #expect(data[a] == value)
            #expect(data[slow] == (i == 0 ? nil : "why A"), "what is shown stays until the answer is there")
            await hub.answer("slow", "why \(value)")
            #expect(data[slow] == "why \(value)")
        }
        #expect(hub.changes.map(\.keys) == [["a", "slow"], ["slow"], ["a"], ["slow"]])
        #expect(hub.changes.map(\.isFirst) == [true, false, false, false])
    }

    @Test("what follows from a late answer comes with it")
    func lateNeeds() async {
        let hub = Script(), data = hub.data()
        let slow = hub.read("slow") { $0.patience = .milliseconds(20) }, why = hub.read("why") { $0.patience = .milliseconds(20) }
        let screen = Screen("s") { known, need in
            need(slow)
            if known[slow] == "down" { need(why) }
        }
        let refresh = Task { await data.refresh(screen) }
        _ = await refresh.value
        #expect(data.isWhole(screen), "drawn without it")
        await hub.answer("slow", "down")
        #expect(data[slow] == nil, "not without its reason")
        try? await Task.sleep(for: .milliseconds(40))
        await hub.answer("why", "the disk is full")
        #expect([data[slow], data[why]] == ["down", "the disk is full"])
        #expect(hub.changes.count == 2)
    }

    @Test("an answer that comes after the person left is nobody's: not shown, not kept, not fresh for the next one")
    func anotherPerson() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a") { $0.keep = { $0.serviceDetails["a"] = $1 } }
        let b = hub.read("b"), slow = hub.read("slow") { $0.patience = .milliseconds(20) }
        let screen = Screen("s") { _, need in
            need(a)
            need(b)
        }
        let refresh = Task { await data.refresh(screen) }
        await hub.answer("a", "Alice's")
        data.reset()
        await hub.answer("b", "Alice's")
        #expect(await refresh.value.isEmpty)
        #expect(data[a] == nil)
        #expect(hub.changes.isEmpty)
        #expect(hub.kept.serviceDetails.isEmpty)
        #expect(data.waitingSince(screen) == nil)
        // Bob's own read asks for everything.
        let next = Task { await data.refresh(screen) }
        await hub.answer("a", "Bob's")
        await hub.answer("b", "Bob's")
        _ = await next.value
        #expect([data[a], data[b]] == ["Bob's", "Bob's"])
        // A late one too.
        let other = Screen("other") { _, need in need(slow) }
        _ = await data.refresh(other)
        data.reset()
        await hub.answer("slow", "Bob's")
        #expect(data[slow] == nil)
    }

    @Test("a screen whose needs grew while it was read asks for the new ones too")
    func grew() async {
        let hub = Script(), data = hub.data()
        let list = hub.read("list"), slow = hub.read("slow"), more = hub.read("more")
        let bar = Screen("bar") { _, need in need(list) }
        let screen = Screen("s") { known, need in
            need(list)
            need(slow)
            if known[list] == "two" { need(more) }
        }
        let first = Task { await data.refresh(screen) }
        await hub.answer("list", "one")
        let second = Task { await data.refresh(bar, maxAge: .zero) }
        await hub.answer("list", "two")
        _ = await second.value
        await hub.answer("slow", "S")
        await hub.answer("more", "M")
        _ = await first.value
        #expect(data.isWhole(screen), "nobody else would read it")
        #expect([data[list], data[slow], data[more]] == ["two", "S", "M"])
    }

    @Test("another screen's read never leaves a hole in the one on show: what its answer adds comes with it")
    func shownStaysWhole() async {
        let hub = Script(), data = hub.data()
        let list = hub.read("list"), count = hub.read("count")
        let setup = { (name: String) in hub.read("setup.\(name)") }
        let services = Screen("services") { known, need in
            need(list)
            for name in (known[list] ?? "").split(separator: ",") { need(setup(String(name))) }
        }
        let bar = Screen("bar") { _, need in
            need(list)
            need(count)
        }
        let first = Task { await data.refresh(services) }
        await hub.answer("list", "diary")
        await hub.answer("setup.diary", "ok")
        _ = await first.value
        // Not on show: the bar's read does not wait for it.
        let behind = Task { await data.refresh(bar, maxAge: .zero) }
        await hub.answer("list", "diary,notes")
        await hub.answer("count", "1")
        _ = await behind.value
        #expect(!data.isWhole(services))
        let again = Task { await data.refresh(services) }
        await hub.answer("setup.notes", "ok")
        _ = await again.value
        // On show: the new service comes with its state, in one change.
        data.shows(services, true)
        hub.changes = []
        let poll = Task { await data.refresh(bar, maxAge: .zero) }
        await hub.answer("list", "diary,notes,photos")
        await hub.answer("count", "2")
        #expect(data[list] == "diary,notes" && data.isWhole(services))
        await hub.answer("setup.photos", "needs setup")
        _ = await poll.value
        #expect(data.isWhole(services))
        #expect(hub.changes.map(\.keys) == [["list", "count", "setup.photos"]])
        #expect(data.isShown(["setup.photos"]))
        data.shows(services, false)
        #expect(!data.isShown(["list"]))
    }

    @Test("«none» is not asked for again by itself, but it is when the person pulls")
    func noneAgain() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a") { $0.hasNone = { $0.code == .notFound } }
        let screen = Screen("s") { _, need in need(a) }
        let first = Task { await data.refresh(screen) }
        await hub.refuse("a", .notFound)
        _ = await first.value
        await data.refresh(screen, maxAge: .milliseconds(1))
        #expect(hub.asked == ["a"])
        let pull = Task { await data.refresh(screen, maxAge: .zero) }
        await hub.answer("a", "A")
        _ = await pull.value
        #expect(data[a] == "A")
    }

    @Test("a snapshot that begins later than the answers has them all")
    func keepsAll() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a") { $0.keep = { $0.serviceDetails["a"] = $1 } }
        let b = hub.read("b") {
            $0.hasNone = { $0.code == .notFound }
            $0.keep = { $0.serviceDetails["b"] = $1 }
        }
        let screen = Screen("s") { _, need in
            need(a)
            need(b)
        }
        let refresh = Task { await data.refresh(screen) }
        await hub.answer("a", "A")
        await hub.refuse("b", .notFound)
        _ = await refresh.value
        hub.kept = HubSnapshot(origin: hub.kept.origin, personID: hub.kept.personID)
        hub.kept.serviceDetails["b"] = "of the last run"
        data.keepAll()
        #expect(hub.kept.serviceDetails == ["a": "A"])
        #expect(hub.kept.none == ["b"])
    }

    @Test("a reduced read asks once for both, and the snapshot keeps only the reduced one")
    func reduced() async {
        let hub = Script()
        let full = hub.read("full")
        let less = full.reduced("less", \.count).with {
            $0.restore = { $0.serviceDetails["less"].flatMap(Int.init) }
            $0.keep = { $0.serviceDetails["less"] = $1.map(String.init) }
        }
        let row = Screen("row") { _, need in need(less) }
        let page = Screen("page") { _, need in
            need.main(full)
            need(less)
        }
        let data = hub.data()
        let refresh = Task { await data.refresh(row) }
        await hub.answer("full", "abc")
        _ = await refresh.value
        #expect(hub.asked == ["full"])
        #expect(data[less] == 3)
        #expect(data.isWhole(page), "the page behind the row is there")
        #expect(hub.kept.serviceDetails == ["less": "3"])
        hub.start = hub.kept
        let next = hub.data()
        #expect(next.isWhole(row))
        #expect(!next.isWhole(page), "the whole of it was never on disk")
    }

    @Test("leaving a screen does not stop its read: it is whole the next time")
    func goesOn() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a")
        let screen = Screen("s") { _, need in need(a) }
        let view = Task { await data.refresh(screen) }
        await hub.settle()
        view.cancel()
        await hub.answer("a", "A")
        _ = await view.value
        #expect(data.isWhole(screen))
    }

    @Test("a screen that is opened does not wait for a read ahead, which is dropped when the session ended")
    func readsAheadAskNobody() async {
        let hub = Script(), data = hub.data()
        let a = hub.read("a")
        let screen = Screen("s") { _, need in need(a) }
        let ahead = Task { await data.refresh(screen, asks: false) }
        await hub.settle()
        let opened = Task { await data.refresh(screen) }
        await hub.settle()
        #expect(hub.asked == ["a", "a"])
        #expect(hub.mayAsk == [false, true])
        await hub.answer("a", "A")
        await hub.answer("a", "A")
        _ = await (ahead.value, opened.value)
        #expect(data.isWhole(screen))
        #expect(hub.changes.count == 1)
    }

    @Test("the own files come first: a launch's first frame has its icons")
    func primes() async {
        let hub = Script(), data = hub.data()
        let list = hub.read("list"), icon = hub.read("icon") { $0.local = { "from disk" } }
        let screen = Screen("s") { known, need in
            need(list)
            if known[list] != nil { need(icon) }
        }
        data.set(list, "L")
        await data.prime(screen)
        #expect(data[icon] == "from disk")
        #expect(data.isWhole(screen))
        #expect(hub.asked.isEmpty)
    }
}
