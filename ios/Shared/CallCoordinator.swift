import Foundation
import HubKit
import OSLog

/// How a call that rang ended, for the system's call screen (CallKit's `CXCallEndedReason`).
enum CallEnd: Sendable, Equatable {
    /// The push could not be opened, or the call could not go on.
    case failed
    /// The call is over by itself: it was read out, missed, or its ring expired.
    case remoteEnded
    /// Another device of the person answered it.
    case answeredElsewhere
    /// Another device of the person declined it.
    case declinedElsewhere
}

/// The system's call screen, as the coordinator needs it: CallKit (`CallKitSystem`) in the app, a stand-in in tests.
@MainActor
protocol CallSystem: AnyObject {
    /// Reports a call that rings: `caller` is the name the screen shows, `handle` what the call is about. Called inside
    /// the push's callback, so it must pass the report to the system before it returns; `completion` comes when the
    /// system took the call, or refused it (Do Not Disturb, a call already up) with its error.
    func reportIncoming(_ call: UUID, caller: String, handle: String,
                        completion: @escaping @MainActor ((any Error)?) -> Void)
    /// The call is over, for this reason: the system takes its screen away.
    func reportEnded(_ call: UUID, reason: CallEnd)
}

/// The app's own words on the call screen (each app fills them from its own strings: `app()` on the iPhone, `watch()`
/// on the watch).
struct CallWords: Sendable, Equatable {
    /// The caller of a call that cannot say whose it is, and of the hub's test call.
    var generic = "Family Hub"
    /// What the screen shows under the caller of a test call.
    var testHandle: String
    /// What a test call says when answered.
    var testSpeech: String
}

/// How a call that rang on this device ended, for the watch's «Последний звонок».
enum CallOutcome: String, Sendable, Equatable, Codable {
    /// Answered here, and read out.
    case answered
    /// Declined here.
    case declined
    /// Nobody answered it: its ring ended, or the hub says it was missed.
    case missed
    /// Another device of the person answered it.
    case answeredElsewhere
    /// Another device of the person declined it.
    case declinedElsewhere
}

/// The state machine behind the system's call screen for a hub's calls (docs/PUSH.md, "Calls"); ported from
/// VoxBridge's `CallCoordinator`, its hub branch only, as proven on devices.
///
/// - **A VoIP push** (`pushReceived`) is reported to CallKit at once, synchronously (the system ends an app that does
///   not, and stops sending it pushes): opened with the device entry of `r`, it rings with the module's name as the
///   caller and the title as the handle (a test call: «Family Hub»); unreadable, not a call, stale (past `exp`), or a
///   second push of a call that rings already or rang here before (`seen`, until `exp` + `PushSeen.callGrace`), it
///   rings as «Family Hub» and ends at once, unless the system says it need not be reported at all (`mustReport`).
/// - **While it rings** the hub is asked where it is every `Timing.poll` ± `Timing.pollJitter`, the first time at once;
///   answered or declined on another device ends the ring as such. No word: it ends at `exp` + `Timing.expiryGrace`.
/// - **Answer**: the hub is told (`CallRetry` until `exp` + 15 s), and once the system has activated the call's audio
///   (or after `Timing.audioWait` anyway) the text is read aloud: `speech`, else `title`, then `body` (a test call: the
///   app's own sentence); then the call ends.
/// - **End** of a call that rings declines it (told with `CallRetry`; the screen's End waits `Timing.decline` at most);
///   of a call being read out stops the voice.
///
/// One call at a time is what the screen allows; a second push is reported, and the system refuses it. No log line
/// holds a module's text, a capability or a key.
@MainActor
final class CallCoordinator {
    struct Timing: Sendable, Equatable {
        var poll: Duration = .seconds(3)
        var pollJitter: Duration = .milliseconds(500)
        /// How long after `exp` a ring nobody ended is ended here: the hub's own word comes first.
        var expiryGrace: Duration = .seconds(1)
        /// The longest a ring lasts here whatever its push says: a clock that is wrong on either side must not leave a
        /// call on the screen for ever.
        var longestRing: Duration = .seconds(90)
        /// How long an answered call waits for the system to activate its audio session before it speaks anyway.
        var audioWait: Duration = .seconds(2)
        /// How long the screen's End of a ringing call waits for the decline to be told.
        var decline: Duration = .seconds(6)
        /// How old its push must be before a call that rang and is over is told to the system as ended; zero tells it
        /// at once. VoxBridge's watch was ended by the system (0xBAADCA11, "no call reported for a VoIP push") about
        /// 7 s after a push whose ring was over sooner; the watch app holds the end for 8 s (`WatchCalls.timing`).
        var earliestEnd: Duration = .zero

        init() {}
    }

    private enum Phase {
        case ringing
        /// Answered: the hub is told, the text is read out.
        case active
    }

    /// A call the system shows.
    @MainActor
    private final class Call {
        let uuid: UUID
        let push: OpenedPush
        let call: PushCall
        let arrived: Date
        var phase = Phase.ringing
        /// The polling and the expiry timer.
        var tasks: [Task<Void, Never>] = []
        /// The system activated the audio session of this answered call.
        var audioOn = false

        init(uuid: UUID, push: OpenedPush, call: PushCall, arrived: Date) {
            self.uuid = uuid
            self.push = push
            self.call = call
            self.arrived = arrived
        }

        func release() {
            for task in tasks { task.cancel() }
            tasks = []
        }

        /// What the log says of the call: its module and the start of its id.
        var label: String { "\(push.payload.module ?? "test") \(call.id.prefix(10))" }
    }

    private let system: any CallSystem
    private let open: @MainActor ([AnyHashable: Any]) throws -> OpenedPush
    private let api: any PushPublicAPI
    private let speaker: any CallSpeaker
    private let words: CallWords
    private let timing: Timing
    private let retry: CallRetry
    private let now: @Sendable () -> Date
    /// The calls that rang here: a replayed or re-sent push of one never rings again.
    private let seen: any PushSeenStore
    private let log = Logger(subsystem: PushConfig.appBundle, category: "calls")
    private var calls: [UUID: Call] = [:]
    /// Calls over here and still on the system's screen until their push is old enough (`Timing.earliestEnd`).
    private var heldEnds: [UUID: (reason: CallEnd, timer: Task<Void, Never>)] = [:]
    /// The answers and declines being told to the hub (tests wait for them).
    private(set) var telling: [Task<Void, Never>] = []
    /// Told how each call that rang here ended: its caller (as the screen showed it), when its push came, and the
    /// outcome. The watch keeps the last one; the iPhone does not listen.
    var onOutcome: (@MainActor (_ caller: String, _ at: Date, _ outcome: CallOutcome) -> Void)?

    /// - Parameters:
    ///   - system: the call screen.
    ///   - open: opens a VoIP push's dictionary (`PushOpener.open`).
    ///   - api: the hub's public call API (`PublicNotifyClient`; FakeHub in tests).
    ///   - speaker: what reads an answered call aloud.
    ///   - seen: the calls that rang here (the list `calls` in the Keychain; in memory in tests).
    init(system: any CallSystem, open: @escaping @MainActor ([AnyHashable: Any]) throws -> OpenedPush,
         api: any PushPublicAPI, speaker: any CallSpeaker, words: CallWords, timing: Timing = Timing(),
         retry: CallRetry = CallRetry(), seen: any PushSeenStore = InMemoryPushSeenStore(),
         now: @escaping @Sendable () -> Date = { Date() }) {
        self.system = system
        self.seen = seen
        self.open = open
        self.api = api
        self.speaker = speaker
        self.words = words
        self.timing = timing
        self.retry = retry
        self.now = now
    }

    /// Whether a call is on the screen, from its ring to its end.
    var hasCall: Bool { !calls.isEmpty }

    // MARK: A push

    /// A VoIP push arrived. Reports a call to the system before it returns; `completion` is the push's own, called
    /// once the system has taken or refused the report, as PushKit wants.
    /// - Parameter mustReport: false only when the system says the push need not be reported (iOS 26.4 and later: the
    ///   app is in front, a call is up, the push is long late); a push that cannot ring is then not reported at all.
    func pushReceived(_ dictionary: [AnyHashable: Any], mustReport: Bool = true,
                      completion: @escaping @MainActor () -> Void) {
        let opened: OpenedPush
        do {
            opened = try open(dictionary)
        } catch {
            log.notice("a VoIP push cannot be opened: \(String(describing: error), privacy: .public)")
            reportAndEnd(because: .failed, mustReport: mustReport, completion: completion)
            return
        }
        guard let pushCall = opened.call else {
            log.notice("a VoIP push carries no call")
            reportAndEnd(because: .failed, mustReport: mustReport, completion: completion)
            return
        }
        guard pushCall.isRinging(at: now()) else {
            log.notice("a VoIP push is stale")
            reportAndEnd(because: .remoteEnded, mustReport: mustReport, completion: completion)
            return
        }
        guard !calls.values.contains(where: { $0.call.id == pushCall.id && $0.call.origin == pushCall.origin }) else {
            log.notice("a second push of a call that rings already")
            reportAndEnd(because: .remoteEnded, mustReport: mustReport, completion: completion)
            return
        }
        let at = now()
        guard seen.markFirst(opened.seenKey, until: max(pushCall.exp, at).addingTimeInterval(PushSeen.callGrace),
                             now: at)
        else {
            log.notice("a second push of a call that rang already")
            reportAndEnd(because: .remoteEnded, mustReport: mustReport, completion: completion)
            return
        }
        // One call at a time on the screen: a held end must not make it refuse this one.
        Array(heldEnds.keys).forEach(tellHeldEnd)
        let call = Call(uuid: UUID(), push: opened, call: pushCall, arrived: now())
        calls[call.uuid] = call
        let (caller, handle) = Self.names(of: opened.payload, words: words)
        system.reportIncoming(call.uuid, caller: caller, handle: handle) { [weak self] error in
            if let self {
                if let error {
                    log.notice("the system took no call \(call.label, privacy: .public): \(Self.describe(error), privacy: .public)")
                    calls[call.uuid] = nil
                } else if calls[call.uuid] === call {
                    startFollowing(call)
                }
            }
            completion()
        }
    }

    /// The caller and the handle the screen shows: the title as the caller (what the call is about, as VoxBridge
    /// shows a reminder's text) and the module's name as the handle; the module's name for both without a title;
    /// «Family Hub» and the app's words for a test call.
    static func names(of payload: PushPayload, words: CallWords) -> (caller: String, handle: String) {
        if payload.kind == .test { return (words.generic, words.testHandle) }
        let module = payload.moduleName ?? payload.module ?? words.generic
        return (payload.title ?? module, module)
    }

    /// What an answered call says: `speech`, else `title`, then `body`; the app's own sentence for a test call.
    static func spokenText(of payload: PushPayload, words: CallWords) -> String {
        if payload.kind == .test { return words.testSpeech }
        return payload.spokenText ?? payload.moduleName ?? words.generic
    }

    /// A push that cannot ring is reported all the same, as «Family Hub», and ended at once: the system would end the
    /// app that did not, and stop sending it pushes. Unless the system said it need not.
    private func reportAndEnd(because reason: CallEnd, mustReport: Bool, completion: @escaping @MainActor () -> Void) {
        guard mustReport else {
            completion()
            return
        }
        let uuid = UUID()
        system.reportIncoming(uuid, caller: words.generic, handle: words.generic) { [weak self] error in
            if error == nil { self?.endUnrung(uuid, because: reason) }
            completion()
        }
    }

    /// Ends a call reported only because its push had to be (unreadable, stale or a repeat): at once, or on the watch
    /// after `Timing.earliestEnd`, the same hold as a call that rang (the watch is ended by the system with 0xBAADCA11
    /// when the call of a VoIP push ends too soon).
    private func endUnrung(_ uuid: UUID, because reason: CallEnd) {
        let hold = timing.earliestEnd
        guard hold > .zero else {
            system.reportEnded(uuid, reason: reason)
            return
        }
        heldEnds[uuid] = (reason, Task { [weak self] in
            try? await Task.sleep(for: hold)
            if !Task.isCancelled { self?.tellHeldEnd(uuid) }
        })
    }

    /// The call is on the screen: ask the hub where it is, and end it at its expiry if nobody does.
    private func startFollowing(_ call: Call) {
        let api = api
        let pushCall = call.call
        call.tasks.append(Task { [weak self, poll = timing.poll, jitter = timing.pollJitter] in
            while !Task.isCancelled {
                var wait = poll + jitter * Double.random(in: -1...1)
                do {
                    let state = try await api.callState(pushCall)
                    self?.heard(state, about: call)
                } catch let error as HubError {
                    if let after = error.retryAfter { wait = max(wait, .seconds(after)) }
                } catch {}
                try? await Task.sleep(for: wait)
            }
        })
        let left = max(call.call.exp.timeIntervalSince(now()), 0)
        let wait = min(.seconds(left), timing.longestRing) + timing.expiryGrace
        call.tasks.append(Task { [weak self] in
            try? await Task.sleep(for: wait)
            guard !Task.isCancelled else { return }
            self?.expired(call)
        })
    }

    /// The hub's word on a call while it rings.
    private func heard(_ state: CallState, about call: Call) {
        guard calls[call.uuid] === call, call.phase == .ringing else { return }
        switch state.state {
        case .ringing: break
        case .answered: ended(call, because: .answeredElsewhere)
        case .declined: ended(call, because: .declinedElsewhere)
        case .missed, .other: ended(call, because: .remoteEnded)
        }
    }

    private func expired(_ call: Call) {
        guard calls[call.uuid] === call, call.phase == .ringing else { return }
        log.info("call \(call.label, privacy: .public) is over by its expiry")
        ended(call, because: .remoteEnded)
    }

    /// A ringing call is over for a reason that is not the person's here: its screen goes.
    private func ended(_ call: Call, because reason: CallEnd) {
        calls[call.uuid] = nil
        call.release()
        switch reason {
        case .answeredElsewhere: record(call, .answeredElsewhere)
        case .declinedElsewhere: record(call, .declinedElsewhere)
        case .remoteEnded, .failed: record(call, .missed)
        }
        let left = timing.earliestEnd - .seconds(now().timeIntervalSince(call.arrived))
        guard left > .zero else {
            system.reportEnded(call.uuid, reason: reason)
            return
        }
        let uuid = call.uuid
        heldEnds[uuid] = (reason, Task { [weak self] in
            try? await Task.sleep(for: left)
            if !Task.isCancelled { self?.tellHeldEnd(uuid) }
        })
    }

    private func tellHeldEnd(_ uuid: UUID) {
        guard let held = heldEnds.removeValue(forKey: uuid) else { return }
        held.timer.cancel()
        system.reportEnded(uuid, reason: held.reason)
    }

    // MARK: What the person does on the screen

    /// Answer was pressed. True: the call is answered (the screen shows it in progress while the text is read); false
    /// for a call that does not ring.
    func answer(_ uuid: UUID) -> Bool {
        guard let call = calls[uuid], call.phase == .ringing else { return false }
        call.release()
        call.phase = .active
        speaker.prepare()
        log.info("answering call \(call.label, privacy: .public)")
        record(call, .answered)
        tell(call.call, answer: true)
        Task { await speak(call) }
        return true
    }

    /// Reads an answered call aloud once the system activated its audio (or after `Timing.audioWait`), then ends it.
    private func speak(_ call: Call) async {
        let step = Duration.milliseconds(100)
        var waited = Duration.zero
        while !call.audioOn, waited < timing.audioWait, calls[call.uuid] === call {
            try? await Task.sleep(for: step)
            waited += step
        }
        guard calls[call.uuid] === call else { return } // ended meanwhile
        await speaker.speak(Self.spokenText(of: call.push.payload, words: words))
        guard calls[call.uuid] === call else { return } // the person ended it while it spoke
        calls[call.uuid] = nil
        system.reportEnded(call.uuid, reason: .remoteEnded)
    }

    /// End was pressed, or the system ends the call. A ringing call is declined: the hub is told, and the screen's End
    /// is fulfilled once that is done or `Timing.decline` passed (the telling goes on meanwhile). An answered call stops
    /// speaking.
    func end(_ uuid: UUID) async {
        heldEnds.removeValue(forKey: uuid)?.timer.cancel() // the system has ended it itself
        guard let call = calls.removeValue(forKey: uuid) else { return }
        let phase = call.phase
        call.release()
        guard phase == .ringing else {
            speaker.stop()
            return
        }
        log.info("declining call \(call.label, privacy: .public)")
        record(call, .declined)
        let job = tell(call.call, answer: false)
        _ = await within(timing.decline) { await job.value }
    }

    /// Tells the hub an answer or a decline, retried until the call's `answerDeadline`.
    @discardableResult
    private func tell(_ call: PushCall, answer: Bool) -> Task<Void, Never> {
        let (api, retry, log) = (api, retry, log)
        let task = Task {
            do {
                try await retry.run(until: call.answerDeadline) {
                    if answer { try await api.answer(call) } else { try await api.decline(call) }
                }
            } catch {
                log.notice("the hub was not told \(answer ? "the answer" : "the decline", privacy: .public): \(String(describing: error), privacy: .public)")
            }
        }
        telling.append(task)
        return task
    }

    /// The system's screen was reset (CallKit's provider reset): every call is over.
    func reset() {
        let all = Array(calls.values)
        calls = [:]
        heldEnds.values.forEach { $0.timer.cancel() }
        heldEnds = [:]
        all.forEach { $0.release() }
        if all.contains(where: { $0.phase == .active }) { speaker.stop() }
    }

    // MARK: The call's audio

    /// The system activated the audio session of the answered call.
    func audioActivated() {
        for call in calls.values where call.phase == .active { call.audioOn = true }
    }

    // MARK: Helpers

    /// Tells `onOutcome` how a call ended.
    private func record(_ call: Call, _ outcome: CallOutcome) {
        onOutcome?(Self.names(of: call.push.payload, words: words).caller, call.arrived, outcome)
    }

    /// `work`'s result, or nil if it takes longer than `limit`; the work is left to finish by itself.
    private func within<T: Sendable>(_ limit: Duration, _ work: @escaping @MainActor () async -> T) async -> T? {
        let (first, sink) = AsyncStream<T?>.makeStream()
        let worker = Task { sink.yield(await work()) }
        let timer = Task {
            _ = try? await Task.sleep(for: limit)
            sink.yield(nil)
        }
        var result: T?
        for await value in first {
            result = value
            break
        }
        worker.cancel()
        timer.cancel()
        sink.finish()
        return result
    }

    /// An error of the system, for the log: its domain and code.
    private static func describe(_ error: any Error) -> String {
        let ns = error as NSError
        return "\(ns.domain) \(ns.code)"
    }
}
