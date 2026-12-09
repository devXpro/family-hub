import AVFAudio
import Foundation
import NaturalLanguage

/// What reads a call aloud once it is answered (docs/PUSH.md, "Calls"): the system's speech synthesizer
/// (`SystemSpeaker`) in the app, a stand-in in tests.
@MainActor
protocol CallSpeaker: AnyObject {
    /// Sets the audio session's category for the call the system carries, before the answer is fulfilled (the
    /// activation is the system's).
    func prepare()
    /// Speaks `text`, and returns when it is said, or was stopped.
    func speak(_ text: String) async
    /// Stops at once (the person ended the call).
    func stop()
}

/// The language a call's text is read in: the one the text is written in, as NaturalLanguage guesses it, among the
/// voices the device has; else the app's own language; else en-US.
enum SpeechLanguage {
    static let fallback = "en-US"

    /// - Parameters:
    ///   - available: the voices' languages, BCP 47 ("en-US", "pl-PL", "ru-RU").
    ///   - preferred: the person's own languages, first first: a region of theirs wins over another of the same
    ///     language.
    ///   - app: the app's language ("ru"), for a text whose language cannot be told or has no voice.
    static func guess(_ text: String, available: [String], preferred: [String] = Locale.preferredLanguages,
                      app: String = Bundle.main.preferredLocalizations.first ?? "en") -> String {
        let recognizer = NLLanguageRecognizer()
        recognizer.processString(text)
        if let language = recognizer.dominantLanguage?.rawValue, language != NLLanguage.undetermined.rawValue,
           let voice = pick(language, available: available, preferred: preferred) {
            return voice
        }
        return pick(base(app), available: available, preferred: preferred)
            ?? pick("en", available: available, preferred: preferred) ?? fallback
    }

    /// A voice language for `language` ("pl"): one of the person's preferred tags of that language if a voice has it,
    /// else the first voice of it.
    static func pick(_ language: String, available: [String], preferred: [String]) -> String? {
        let wanted = base(language)
        let voices = available.filter { base($0) == wanted }
        guard !voices.isEmpty else { return nil }
        for tag in preferred where base(tag) == wanted {
            if let match = voices.first(where: { $0.caseInsensitiveCompare(tag) == .orderedSame }) { return match }
        }
        if wanted == "en", let us = voices.first(where: { $0 == fallback }) { return us }
        return voices.sorted().first
    }

    /// "pt" of "pt-BR", "zh" of "zh-Hans".
    static func base(_ tag: String) -> String {
        String(tag.split(whereSeparator: { $0 == "-" || $0 == "_" }).first ?? "").lowercased()
    }
}

/// The system's speech synthesizer, in the audio session of the call the system carries.
@MainActor
final class SystemSpeaker: NSObject, CallSpeaker, AVSpeechSynthesizerDelegate {
    private let synthesizer = AVSpeechSynthesizer()
    private var done: CheckedContinuation<Void, Never>?
    /// The utterance `done` waits for: a late word of one stopped before must not end the next.
    private var current: ObjectIdentifier?

    override init() {
        super.init()
        synthesizer.delegate = self
    }

    func prepare() {
        let session = AVAudioSession.sharedInstance()
        // As VoxBridge, proven on devices: the call's own route, the speaker unless a headset is on (the watch has no
        // `defaultToSpeaker`: its speaker is the route).
        #if os(watchOS)
        try? session.setCategory(.playAndRecord, mode: .voiceChat, policy: .default, options: [.allowBluetoothHFP])
        #else
        try? session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetoothHFP, .defaultToSpeaker])
        #endif
    }

    func speak(_ text: String) async {
        stop()
        let utterance = AVSpeechUtterance(string: text)
        let language = SpeechLanguage.guess(text, available: AVSpeechSynthesisVoice.speechVoices().map(\.language))
        utterance.voice = AVSpeechSynthesisVoice(language: language)
            ?? AVSpeechSynthesisVoice(language: SpeechLanguage.fallback)
        await withCheckedContinuation { continuation in
            done = continuation
            current = ObjectIdentifier(utterance)
            synthesizer.speak(utterance)
        }
    }

    func stop() {
        if synthesizer.isSpeaking { synthesizer.stopSpeaking(at: .immediate) }
        finished(current)
    }

    private func finished(_ utterance: ObjectIdentifier?) {
        guard utterance == current else { return }
        current = nil
        done?.resume()
        done = nil
    }

    nonisolated func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        let id = ObjectIdentifier(utterance)
        Task { @MainActor in self.finished(id) }
    }

    nonisolated func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
        let id = ObjectIdentifier(utterance)
        Task { @MainActor in self.finished(id) }
    }
}
