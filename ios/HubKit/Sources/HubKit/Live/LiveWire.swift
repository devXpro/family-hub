import Foundation

// A live session's wire (docs/CONTRACT.md, "Live sessions"; the hub's `pkg/contract/live.go`): a module streams its
// screen to one person's viewer, one JPEG frame after another (and `focus`, the page's focused field, so a phone can
// raise its keyboard), and gets that person's pointer, wheel, keys, text and «done» back. The hub relays both ways and checks the person; it reads nothing. Everything the module sends is untrusted
// here: a frame is decoded only as a JPEG of a bounded size (`LiveFrameDecoder`), and `meta`'s title and address are
// plain text with their format characters taken out (`LiveText`).

/// The fixed names and limits of the wire.
public enum LiveWire {
    /// The type byte of a binary message that carries one full JPEG frame (`contract.LiveFrame`).
    public static let frameType: UInt8 = 0x01
    /// The largest binary message the hub relays, its type byte included (`LiveMaxBinary`).
    public static let maxBinary = 512 << 10
    /// The largest text message either way (`LiveMaxText`).
    public static let maxText = 8 << 10
    /// The largest text a `text` input may carry, in UTF-8 bytes (`LiveMaxTextInput`).
    public static let maxTextInput = 4 << 10
    /// The most characters (Unicode scalars, Go's runes) one paste may carry in all its parts (`LivePasteMax`).
    public static let pasteMax = 20000
    /// The most bytes of text one `paste` part carries, counted as its JSON encodes it (`LivePastePartBytes`): a long
    /// paste goes in parts, as one message over `maxText` makes the hub close the viewer (4008), and text that JSON
    /// escapes (quotes, backslashes, control characters) goes in smaller ones.
    public static let pastePartBytes = 6000
    /// A frame's size before the module's `meta` says otherwise.
    public static let defaultSize = LiveSize(width: 1280, height: 800)

    /// A session id of the hub's form: "l-" and 16 lowercase hex digits (`LiveSessionPattern`).
    public static func isSessionID(_ s: String) -> Bool {
        let u = Array(s.utf8)
        guard u.count == 18, u[0] == UInt8(ascii: "l"), u[1] == UInt8(ascii: "-") else { return false }
        return u[2...].allSatisfy { (0x30...0x39).contains($0) || (0x61...0x66).contains($0) }
    }

    /// The viewer's WebSocket path at the hub: `/api/account/modules/{module}/live/{session}`, nil for a module id
    /// that is not a hub module id or a session id that is not the hub's form.
    public static func viewerPath(module: String, session: String) -> String? {
        guard isModuleID(module), isSessionID(session) else { return nil }
        return "/api/account/modules/\(module)/live/\(session)"
    }

    /// A module id of the manifest's form (`^[a-z][a-z0-9-]{1,30}$`).
    public static func isModuleID(_ s: String) -> Bool {
        let u = Array(s.utf8)
        guard (2...31).contains(u.count), (0x61...0x7A).contains(u[0]) else { return false }
        return u.allSatisfy { (0x61...0x7A).contains($0) || (0x30...0x39).contains($0) || $0 == UInt8(ascii: "-") }
    }
}

/// A frame's size in the page's pixels.
public struct LiveSize: Sendable, Hashable {
    public var width: Int
    public var height: Int

    public init(width: Int, height: Int) {
        self.width = width
        self.height = height
    }

    /// Width over height; 1.6 for a size that is not one.
    public var aspect: Double { width > 0 && height > 0 ? Double(width) / Double(height) : 1.6 }
}

/// The module's `meta`: the frame's size, the page's title and its address. Title and address are the page's words,
/// shown strictly as text.
public struct LiveMeta: Sendable, Hashable {
    public var size: LiveSize
    public var title: String
    public var url: String

    public init(size: LiveSize, title: String = "", url: String = "") {
        self.size = size
        self.title = title
        self.url = url
    }
}

/// The module's `state`: `live`, `waiting`, `watching`, `done` or `ended` (any other word is kept as it came), with an
/// optional reason.
public struct LiveModuleState: Sendable, Hashable {
    public var state: String
    public var reason: String

    public init(state: String, reason: String = "") {
        self.state = state
        self.reason = reason
    }

    /// Why an `ended` came, when its reason is a token the viewers know (docs/CONTRACT.md "Messages"); nil for any
    /// other reason, none, or another state. The app shows its own words for it, never the module's string.
    public var endReason: LiveEndReason? {
        state == "ended" ? LiveEndReason(rawValue: reason) : nil
    }

    /// `watching`: the screen is view-only (the watch mode). The assistant keeps working, the person sees it live, and
    /// no input of theirs goes to the page until they take control (`LiveInput.take`).
    public var isWatching: Bool { state == "watching" }

    /// Why a `live` came, when its reason is a token the viewers know; nil for any other reason, none, or another
    /// state. The app shows its own words for it, never the module's string.
    public var controlReason: LiveControlReason? {
        state == "live" ? LiveControlReason(rawValue: reason) : nil
    }

    /// Why a `live`, `waiting` or `watching` came, when its reason says the program behind the screen restarted and
    /// the screen goes on; nil for any other reason, none, or another state (`live` with `handoff` is only a
    /// `controlReason`). The app shows its own words for it, never the module's string.
    public var restartReason: LiveRestartReason? {
        state == "live" || state == "waiting" || state == "watching" ? LiveRestartReason(rawValue: reason) : nil
    }
}

/// The module's restart reasons the viewers know: the program behind the screen (the module's browser) started again,
/// and the screen goes on.
public enum LiveRestartReason: String, Sendable, Hashable {
    /// A page used too much memory.
    case memory
    /// It crashed.
    case crash
}

/// The module's `live` reasons the viewers know.
public enum LiveControlReason: String, Sendable, Hashable {
    /// The assistant asked the person to step in while they were watching: the screen switched to control.
    case handoff
}

/// The module's `ended` reasons the viewers know.
public enum LiveEndReason: String, Sendable, Hashable {
    /// The module closed the person's own screen because nobody used it for a while.
    case idle
}

/// The kind of the page's focused field, as the module's `focus` names it; any word this app does not know is `other`.
public enum LiveFieldKind: String, Sendable, Hashable {
    case text, email, password, number, tel, url, search, textarea
    /// A contenteditable element or a custom widget.
    case other
}

/// The module's `focus` (module → viewer, on change only): whether the page's focused element takes typing, and if
/// so its kind, its `inputmode`, its `enterkeyhint`, whether it asks for a one-time code, and its rect, 0…1 over the
/// frame. Never the field's value or its length.
public struct LiveFocus: Sendable, Hashable {
    /// The focused element takes typing; false is a blur (nothing else is read then).
    public var editable: Bool
    public var kind: LiveFieldKind
    /// The element's `inputmode` ("numeric", "decimal", "email"…), a lowercase token; "" when none.
    public var mode: String
    /// The element's `enterkeyhint` ("next", "go", "search"…), a lowercase token; "" when none.
    public var enter: String
    /// `autocomplete="one-time-code"`.
    public var otp: Bool
    /// Where the field is, 0…1 over the frame; nil when the module did not say (or said it badly).
    public var rect: CGRect?

    public init(editable: Bool, kind: LiveFieldKind = .text, mode: String = "", enter: String = "", otp: Bool = false,
                rect: CGRect? = nil) {
        self.editable = editable
        self.kind = kind
        self.mode = mode
        self.enter = enter
        self.otp = otp
        self.rect = rect
    }

    /// Nothing that takes typing has the focus.
    public static let blur = LiveFocus(editable: false)

    /// A `focus` message's object: `editable` must be true for a field, anything else is a blur.
    static func decode(_ obj: [String: Any]) -> LiveFocus {
        guard isTrue(obj["editable"]) else { return .blur }
        let kind = (obj["kind"] as? String).map { LiveFieldKind(rawValue: $0) ?? .other } ?? .text
        return LiveFocus(editable: true, kind: kind, mode: token(obj["mode"]), enter: token(obj["enter"]),
                         otp: isTrue(obj["otp"]), rect: rect(obj))
    }

    /// JSON's `true` only: not a number 1, which JSONSerialization also bridges to a true `Bool`.
    static func isTrue(_ v: Any?) -> Bool {
        guard let n = v as? NSNumber, CFGetTypeID(n) == CFBooleanGetTypeID() else { return false }
        return n.boolValue
    }

    /// A short lowercase word of letters and dashes, as `inputmode` and `enterkeyhint` are; "" for anything else.
    static func token(_ v: Any?) -> String {
        guard let s = (v as? String)?.lowercased(), (1...16).contains(s.utf8.count),
              s.utf8.allSatisfy({ (0x61...0x7A).contains($0) || $0 == UInt8(ascii: "-") })
        else { return "" }
        return s
    }

    /// The rect of `x`, `y`, `w`, `h`, each a finite number: clamped to the frame; nil when one is missing or the
    /// rect is empty.
    static func rect(_ obj: [String: Any]) -> CGRect? {
        let v = ["x", "y", "w", "h"].compactMap { (obj[$0] as? NSNumber)?.doubleValue }
        guard v.count == 4, v.allSatisfy(\.isFinite) else { return nil }
        let x = min(max(v[0], 0), 1), y = min(max(v[1], 0), 1)
        let w = min(max(v[2], 0), 1 - x), h = min(max(v[3], 0), 1 - y)
        guard w > 0, h > 0 else { return nil }
        return CGRect(x: x, y: y, width: w, height: h)
    }
}

/// The keys a phone sends as `key` (its keyboard types every other character as `text`): the names a browser's
/// KeyboardEvent gives them, as `key` and as `code`.
public enum LiveKey: String, Sendable, Hashable {
    case backspace = "Backspace"
    case enter = "Enter"
    case tab = "Tab"
}

/// A message to the viewer, as it reads it: the hub's `session`, then the module's `meta`, `state`, `focus` and
/// frames.
public enum LiveMessage: Sendable, Equatable {
    /// The hub's own first message on connect (UI0 §7.7): the session's title as `live.create` stored it, the words
    /// the module wrote for the person, attribution included. The hub drops a module's `session`.
    case session(title: String)
    case meta(LiveMeta)
    case state(LiveModuleState)
    /// The page's focused field changed (optional: a module may never send it).
    case focus(LiveFocus)
    /// One JPEG frame: the bytes after the type byte, not decoded yet.
    case frame(Data)
    /// Where the assistant clicked, 0…1 over the frame (optional: the viewer draws the agent's ripple there).
    case tap(x: Double, y: Double)
    /// A calm result line about the person's own request (optional).
    case notice(LiveNotice)

    /// The hub's `session`.
    public var isSession: Bool {
        if case .session = self { true } else { false }
    }

    /// A text message: `session`, `meta`, `state`, `focus`, `tap` or `notice`; nil for anything else (another type, bad JSON, too long), which
    /// the viewer skips as the contract says.
    public static func decode(text: String) -> LiveMessage? {
        decode(textData: Data(text.utf8))
    }

    /// A text message's bytes, read only when they are exactly one JSON object: data that starts with a UTF-8 byte
    /// order mark (EF BB BF) is refused before it is read (SR3-hub I1: JSONSerialization skips a leading mark, and the
    /// hub's filter of the module's `session` does not see through one, so a forged `session` would read as the hub's
    /// own). JSONSerialization itself refuses comments, data after the object and a second object.
    public static func decode(textData data: Data) -> LiveMessage? {
        guard data.count <= LiveWire.maxText, !data.starts(with: [0xEF, 0xBB, 0xBF]),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let t = obj["t"] as? String
        else { return nil }
        switch t {
        case "session":
            guard let title = obj["title"] as? String else { return nil }
            return .session(title: LiveText.clean(title))
        case "meta":
            let w = (obj["w"] as? NSNumber)?.intValue ?? 0
            let h = (obj["h"] as? NSNumber)?.intValue ?? 0
            let size = (1...16384).contains(w) && (1...16384).contains(h) ? LiveSize(width: w, height: h)
                                                                           : LiveWire.defaultSize
            return .meta(LiveMeta(size: size, title: LiveText.clean(obj["title"] as? String ?? ""),
                                  url: LiveText.clean(obj["url"] as? String ?? "")))
        case "state":
            guard let state = obj["state"] as? String else { return nil }
            return .state(LiveModuleState(state: state, reason: LiveText.clean(obj["reason"] as? String ?? "")))
        case "focus":
            return .focus(LiveFocus.decode(obj))
        case "tap":
            // Only the agent's clicks come: the person's own taps are drawn on the phone and never echoed.
            guard obj["by"] as? String == "agent", let x = obj["x"] as? NSNumber, let y = obj["y"] as? NSNumber,
                  x.doubleValue.isFinite, y.doubleValue.isFinite
            else { return nil }
            return .tap(x: LiveInput.unit(x.doubleValue), y: LiveInput.unit(y.doubleValue))
        case "notice":
            return LiveNotice.decode(obj).map { .notice($0) }
        default:
            return nil
        }
    }

    /// A binary message: a frame when its type byte is `LiveWire.frameType`, its size within the hub's limit and its
    /// bytes start as a JPEG's; nil otherwise.
    public static func decode(binary: Data) -> LiveMessage? {
        guard binary.count > 4, binary.count <= LiveWire.maxBinary, binary.first == LiveWire.frameType else {
            return nil
        }
        let jpeg = binary.dropFirst()
        let start = jpeg.startIndex
        guard jpeg[start] == 0xFF, jpeg[start + 1] == 0xD8, jpeg[start + 2] == 0xFF else { return nil }
        return .frame(Data(jpeg))
    }
}

/// The module's `notice`: the result of the person's `paste` or `navigate`, by a code the viewers know. Any other code
/// is skipped. The app shows its own words for it, never the module's.
public enum LiveNotice: Sendable, Hashable {
    /// `address_refused`: the address is closed to the browser (its scheme or host); the page stays.
    case addressRefused
    /// `nothing_focused`: a paste came with no editable field focused.
    case nothingFocused
    /// `navigate_failed`: the address was allowed but the page did not open.
    case navigateFailed
    /// `paste_partial`: `n` of `of` characters went in.
    case pastePartial(n: Int, of: Int)
    /// `paste_done`: all of it went in, `n` of `of` characters (both 0 when the module did not count them: the viewer
    /// stays silent then).
    case pasteDone(n: Int, of: Int)

    static func decode(_ obj: [String: Any]) -> LiveNotice? {
        switch obj["code"] as? String {
        case "address_refused": return .addressRefused
        case "nothing_focused": return .nothingFocused
        case "navigate_failed": return .navigateFailed
        case "paste_done":
            guard let n = count(obj["n"]), let of = count(obj["of"]), n <= of else { return .pasteDone(n: 0, of: 0) }
            return .pasteDone(n: n, of: of)
        case "paste_partial":
            guard let n = count(obj["n"]), let of = count(obj["of"]), n <= of, of > 0 else { return nil }
            return .pastePartial(n: n, of: of)
        default: return nil
        }
    }

    /// A whole count of characters, 0…10 000 000; nil for anything else (no Int conversion that could trap on a
    /// 32-bit watch).
    private static func count(_ v: Any?) -> Int? {
        guard let d = (v as? NSNumber)?.doubleValue, d.isFinite, d >= 0, d <= 10_000_000, d == d.rounded() else {
            return nil
        }
        return Int(d)
    }
}

/// What the viewer sends the module: the person's input and requests (always JSON text).
public enum LiveInput: Sendable, Equatable {
    public enum Phase: String, Sendable {
        case down, move, up
    }

    /// A key going down or up.
    public enum KeyPhase: String, Sendable {
        case down, up
    }

    /// A pointer event at x and y, 0…1 over the frame, with the left button.
    case pointer(Phase, x: Double, y: Double)
    /// A scroll by dx and dy page pixels at x and y (0…1). A delta of 100 is one wheel notch.
    case wheel(x: Double, y: Double, dx: Double, dy: Double)
    /// A key going down or up, with no modifiers.
    case key(KeyPhase, LiveKey)
    /// Text to type as it is (at most `LiveWire.maxTextInput` bytes: longer text is not sent).
    case text(String)
    /// The person is finished.
    case done
    /// The person wants control of a screen they watch.
    case take
    /// The viewer's size in points and its pixel scale.
    case hello(width: Int, height: Int, scale: Double)
    /// Part `part` of `parts` (from 1) of the phone's clipboard text for the page's focused field: each part at most
    /// `LiveWire.pastePartBytes` as JSON encodes it, cut on rune boundaries, sent in order; the module inserts each as it comes
    /// (`pasteParts` makes them).
    case paste(String, part: Int, parts: Int)
    /// An address for the active tab; the module applies the agent's own rules to it.
    case navigate(String)
    /// Reload the active tab.
    case reload

    /// The message's JSON text; nil for a text over its limit, or a message over `LiveWire.maxText` bytes.
    public var json: String? {
        var m = Wire(t: "")
        switch self {
        case .pointer(let phase, let x, let y):
            m = Wire(t: "pointer", phase: phase.rawValue, x: Self.unit(x), y: Self.unit(y), button: "left")
        case .wheel(let x, let y, let dx, let dy):
            m = Wire(t: "wheel", x: Self.unit(x), y: Self.unit(y), dx: Self.whole(dx), dy: Self.whole(dy))
        case .key(let phase, let key):
            m = Wire(t: "key", phase: phase.rawValue, key: key.rawValue, code: key.rawValue)
        case .text(let s):
            guard !s.isEmpty, s.utf8.count <= LiveWire.maxTextInput else { return nil }
            m = Wire(t: "text", text: s)
        case .done:
            m = Wire(t: "done")
        case .take:
            m = Wire(t: "take")
        case .hello(let w, let h, let scale):
            m = Wire(t: "hello", w: w, h: h, scale: scale.isFinite ? scale : 1)
        case .paste(let s, let part, let parts):
            guard !s.isEmpty, (1...max(parts, 1)).contains(part), Self.escapedLength(s) <= LiveWire.pastePartBytes,
                  parts <= LiveWire.pasteMax
            else { return nil }
            m = Wire(t: "paste", text: s, part: part, parts: parts)
        case .navigate(let url):
            guard !url.isEmpty else { return nil }
            m = Wire(t: "navigate", url: url)
        case .reload:
            m = Wire(t: "reload")
        }
        guard let data = Self.encode(m), data.count <= LiveWire.maxText else { return nil }
        return String(decoding: data, as: UTF8.self)
    }

    private static func encode(_ m: Wire) -> Data? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return try? encoder.encode(m)
    }

    /// The clipboard's `text` as the `paste` messages that carry it, in order: at most `LiveWire.pasteMax` runes in
    /// all (the rest is not sent), cut on rune boundaries into parts of at most `LiveWire.pastePartBytes` as JSON
    /// encodes the text, so each whole message keeps well under `LiveWire.maxText`. `sent` and `total` count runes, so a
    /// cut is said honestly («n of m»).
    public static func pasteParts(_ text: String) -> (parts: [LiveInput], sent: Int, total: Int) {
        let total = text.unicodeScalars.count
        var texts: [String] = []
        var piece = String.UnicodeScalarView()
        var size = 0, sent = 0
        for u in text.unicodeScalars {
            if sent == LiveWire.pasteMax { break }
            let n = escapedLength(u)
            if size + n > LiveWire.pastePartBytes {
                texts.append(String(piece))
                piece = String.UnicodeScalarView()
                size = 0
            }
            piece.append(u)
            size += n
            sent += 1
        }
        if !piece.isEmpty { texts.append(String(piece)) }
        let count = texts.count
        return (texts.enumerated().map { .paste($0.element, part: $0.offset + 1, parts: count) }, sent, total)
    }

    /// A text's length as a JSON string encodes it (without the quotes around it).
    static func escapedLength(_ s: String) -> Int {
        s.unicodeScalars.reduce(0) { $0 + escapedLength($1) }
    }

    /// A rune's length in a JSON string: the quote and the backslash escaped, a control character as `\n` or
    /// `\u00XX`, anything else as its UTF-8.
    private static func escapedLength(_ u: Unicode.Scalar) -> Int {
        switch u.value {
        case 0x22, 0x5C, 0x08, 0x09, 0x0A, 0x0C, 0x0D: 2
        case 0..<0x20: 6
        default: String(u).utf8.count
        }
    }

    /// The JSON of every input; absent fields are left out.
    private struct Wire: Encodable {
        var t: String
        var phase: String?
        var x: Double?
        var y: Double?
        var button: String?
        var dx: Double?
        var dy: Double?
        var key: String?
        var code: String?
        var text: String?
        var part: Int?
        var parts: Int?
        var url: String?
        var w: Int?
        var h: Int?
        var scale: Double?
    }

    /// A scroll distance in whole pixels, at most 10 000 either way.
    static func whole(_ v: Double) -> Double {
        guard v.isFinite else { return 0 }
        return min(max(v, -10000), 10000).rounded()
    }

    /// A coordinate clamped to 0…1 and rounded to 4 decimals (a tenth of a pixel on a 1280 px frame).
    static func unit(_ v: Double) -> Double {
        guard v.isFinite else { return 0 }
        return (min(max(v, 0), 1) * 10000).rounded() / 10000
    }
}

/// How a viewer's WebSocket ended: its close code (`contract.LiveClose…`, or a WebSocket one) and reason.
public struct LiveClose: Sendable, Hashable {
    /// The close code; `abnormal` (1006) when the line dropped without one.
    public var code: Int
    public var reason: String

    public init(code: Int, reason: String = "") {
        self.code = code
        self.reason = reason
    }

    public static let normal = 1000
    public static let goingAway = 1001
    public static let abnormal = 1006
    /// Ended by the module (`live.delete`, or its WebSocket closed normally).
    public static let ended = 4000
    /// The session reached its end.
    public static let expired = 4001
    /// Another viewer opened the session.
    public static let replaced = 4002
    /// The person may no longer use the module, or their sign-in ended.
    public static let access = 4003
    /// No such session for this person.
    public static let unknown = 4004
    /// A limit was broken; reason `idle` after two minutes without a frame or input.
    public static let limits = 4008
    /// The module cannot be reached.
    public static let unavailable = 4009
}

/// A page's address as the viewer's bar shows it: the scheme and host (in the label colour), then the rest.
public struct LiveAddressParts: Sendable, Hashable {
    public var host: String
    public var rest: String

    public init(host: String, rest: String) {
        self.host = host
        self.rest = rest
    }
}

/// Untrusted words of a page (its title, its address): shown as plain text, never as markup or a link.
public enum LiveText {
    /// The page's address for the bar, in visible ASCII only (SR3-hub I3): the host as `URL` makes it, an
    /// internationalized name in its `xn--` form, so a look-alike of another domain shows as the gibberish it is;
    /// no user info; the path, query and fragment percent-encoded. Text that is no URL with a host is all "rest", with
    /// anything outside visible ASCII percent-encoded too.
    public static func address(_ raw: String) -> LiveAddressParts {
        guard let url = URL(string: raw), let c = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let scheme = c.scheme, let host = c.encodedHost, !host.isEmpty
        else { return LiveAddressParts(host: "", rest: ascii(raw)) }
        var head = "\(scheme.lowercased())://\(host.lowercased())"
        if let port = c.port { head += ":\(port)" }
        var rest = c.percentEncodedPath
        if let q = c.percentEncodedQuery { rest += "?" + q }
        if let f = c.percentEncodedFragment { rest += "#" + f }
        return LiveAddressParts(host: ascii(head), rest: ascii(rest))
    }

    /// `s` with every character outside visible ASCII (and the space) percent-encoded as its UTF-8 bytes.
    static func ascii(_ s: String) -> String {
        var out = ""
        for byte in s.utf8 {
            if (0x21...0x7E).contains(byte) {
                out.unicodeScalars.append(Unicode.Scalar(byte))
            } else {
                out += String(format: "%%%02X", byte)
            }
        }
        return out
    }

    /// `s` without control and format characters (bidi overrides and isolates, zero-width marks): a line break or a
    /// tab becomes a space, the others go; trimmed, and cut to 2048 characters.
    public static func clean(_ s: String) -> String {
        var out = String.UnicodeScalarView()
        for u in s.unicodeScalars {
            switch u.properties.generalCategory {
            case .lineSeparator, .paragraphSeparator:
                out.append(" ")
            case .control:
                if u == "\n" || u == "\r" || u == "\t" { out.append(" ") }
            case .format:
                break
            default:
                out.append(u)
            }
        }
        let trimmed = String(out).trimmingCharacters(in: .whitespaces)
        return trimmed.count > 2048 ? String(trimmed.prefix(2048)) : trimmed
    }
}
