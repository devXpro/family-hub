import Foundation
import HubKit
import SwiftUI

// The rules of the Управление screens that are not drawing: the web's `lib/alerts`, `lib/release`, `lib/status` and
// `lib/links`, in one place so they can be tested without a view.

// MARK: Alerts

/// One module's active alerts: the module as a whole (it answers no family) and its families, by account id.
struct ModuleAlerts: Equatable {
    var whole: ModuleAlert?
    var accounts: [ModuleAlert] = []

    var isEmpty: Bool { whole == nil && accounts.isEmpty }

    static func of(_ alerts: [ModuleAlert], module: String) -> ModuleAlerts {
        let mine = alerts.filter { $0.module == module }
        let accounts = mine.filter { $0.account != nil }.sorted { ($0.account ?? "") < ($1.account ?? "") }
        return ModuleAlerts(whole: mine.first { $0.account == nil }, accounts: accounts)
    }
}

// MARK: Releases

/// A commit as git abbreviates it, 7 characters: the name of a version without a release tag.
func abbrevCommit(_ commit: String) -> String { String(commit.prefix(7)) }

/// The first 12 characters of a commit, as the deployer tags images.
func shortCommit(_ commit: String) -> String { String(commit.prefix(12)) }

/// A version's name: its release tag, else its commit.
func releaseName(_ ref: ReleaseRef) -> String {
    if let tag = ref.tag, !tag.isEmpty { return tag }
    return abbrevCommit(ref.commit)
}

/// A module's update row (A6).
enum UpdateLook: Equatable {
    /// The deployer is still asked, or cannot tell: the plain «Обновить».
    case plain
    /// «Обновить: from → to», and the release's page when it has one.
    case update(from: String, to: String, url: URL?)
    /// The latest version runs: by its tag, else by its commit.
    case latest(tag: String?, commit: String)

    init(_ release: ModuleRelease?) {
        guard let release, release.state != .unknown, let latest = release.latest else {
            self = .plain
            return
        }
        if release.update {
            self = .update(from: releaseName(release.installed), to: releaseName(latest),
                           url: latest.url.flatMap { $0.isEmpty ? nil : webURL($0) })
        } else {
            let tag = release.installed.tag
            self = .latest(tag: tag?.isEmpty == false ? tag : nil, commit: abbrevCommit(release.installed.commit))
        }
    }
}

/// The ref an update plans by default: the latest release's tag, or for a repo without releases the allowed branch
/// whose head it compared. Nil when the deployer cannot tell (the form then starts at `main`).
func updateRef(_ release: ModuleRelease?) -> String? {
    guard let release, release.state != .unknown, let latest = release.latest else { return nil }
    if let tag = latest.tag, !tag.isEmpty { return tag }
    if let branch = latest.branch, !branch.isEmpty { return branch }
    return nil
}

/// Whether a plan resolves to the version module `module` runs: the same commit at the repo's root. Such a plan has
/// nothing to deploy. A module still deployed from a folder moves to the root even at the same commit.
func planIsInstalled(commit: String, module: AdminModule?) -> Bool {
    guard let module, !commit.isEmpty else { return false }
    return commit == module.commit && module.path.isEmpty
}

/// An `https` link, or nil: a release page comes from the hub, so it is checked before it opens.
func webURL(_ string: String) -> URL? {
    guard let url = URL(string: string), url.scheme == "https", url.host != nil else { return nil }
    return url
}

// MARK: Repositories

enum RepoInput {
    private static var canonical: Regex<Substring> { /^github\.com\/[A-Za-z0-9-]+\/[A-Za-z0-9._-]+$/ }

    /// Accepts "owner/name", "github.com/owner/name" or an https GitHub URL (with or without `.git`) and returns the
    /// deployer's form "github.com/owner/name", or nil.
    static func normalize(_ raw: String) -> String? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasSuffix(".git") { s.removeLast(4) }
        while s.hasSuffix("/") { s.removeLast() }
        if s.hasPrefix("https://") { s.removeFirst(8) }
        if !s.hasPrefix("github.com/") { s = "github.com/" + s }
        return s.wholeMatch(of: canonical) == nil ? nil : s
    }

    /// A deployer repo ("github.com/owner/name") as a link to its GitHub page, or nil for anything else.
    static func githubURL(_ repo: String) -> URL? {
        let trimmed = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.wholeMatch(of: canonical) != nil else { return nil }
        return URL(string: "https://" + trimmed)
    }
}

// MARK: Jobs

/// How a step shows in the step list.
enum StepLook: Equatable {
    case pending, running, done, failed
}

struct StepRow: Equatable, Identifiable {
    var index: Int
    var step: JobStep
    var look: StepLook

    var id: String { "\(index)-\(step.name)" }
}

extension Job {
    /// The job's steps on the step list's states. The deployer's step words are free-form, so anything that means
    /// finished counts as done. A failed job whose steps name no failure failed at its first unfinished step; a
    /// running job whose steps name no running step runs its first pending one.
    var stepRows: [StepRow] {
        var rows = steps.enumerated().map { StepRow(index: $0.offset, step: $0.element, look: Self.look(of: $0.element.state)) }
        switch state {
        case .succeeded:
            for i in rows.indices { rows[i].look = .done }
        case .failed:
            for i in rows.indices where rows[i].look == .running { rows[i].look = .failed }
            if !rows.contains(where: { $0.look == .failed }), let i = rows.firstIndex(where: { $0.look != .done }) {
                rows[i].look = .failed
            }
        case .running:
            if !rows.contains(where: { $0.look == .running }), let i = rows.firstIndex(where: { $0.look == .pending }) {
                rows[i].look = .running
            }
        default:
            break
        }
        return rows
    }

    private static func look(of state: JobState) -> StepLook {
        switch state {
        case .succeeded: .done
        case .running: .running
        case .failed: .failed
        case .other(let word): ["done", "ok", "skipped"].contains(word) ? .done : .pending
        default: .pending
        }
    }
}

/// A step's name as a person reads it: the app's words, else the name with a capital and spaces.
func humanStepName(_ name: String) -> String {
    let known: LocalizedStringResource? = switch name {
    case "fetch": L.Admin.step_fetch
    case "resolve": L.Admin.step_resolve
    case "check": L.Admin.step_check
    case "build": L.Admin.step_build
    case "sandbox": L.Admin.step_sandbox
    case "swap": L.Admin.step_swap
    case "health": L.Admin.step_health
    case "start": L.Admin.step_start
    case "stop": L.Admin.step_stop
    case "remove": L.Admin.step_remove
    case "wipe": L.Admin.step_wipe
    case "rollback": L.Admin.step_rollback
    default: nil
    }
    if let known { return String(localized: known) }
    let spaced = name.replacingOccurrences(of: "_", with: " ").replacingOccurrences(of: "-", with: " ")
    return spaced.prefix(1).uppercased() + spaced.dropFirst()
}

/// What a job is for, as the web's `job.title.<kind>` / `job.done.<kind>` know it.
enum JobKind: String, Equatable {
    case deploy, remove, rollback, start, stop, wipe

    init(_ wire: String) { self = JobKind(rawValue: wire) ?? .deploy }

    func title(_ module: String) -> LocalizedStringResource {
        switch self {
        case .deploy: L.Admin.title_deploy(module)
        case .remove: L.Admin.title_remove(module)
        case .rollback: L.Admin.title_rollback(module)
        case .start: L.Admin.title_start(module)
        case .stop: L.Admin.title_stop(module)
        case .wipe: L.Admin.title_wipe(module)
        }
    }

    func done(_ module: String) -> LocalizedStringResource {
        switch self {
        case .deploy: L.Admin.done_deploy(module)
        case .remove: L.Admin.done_remove(module)
        case .rollback: L.Admin.done_rollback(module)
        case .start: L.Admin.done_start(module)
        case .stop: L.Admin.done_stop(module)
        case .wipe: L.Admin.done_wipe(module)
        }
    }
}

// MARK: Module state

extension ModuleState {
    var words: LocalizedStringResource {
        switch self {
        case .deploying: L.Admin.stateDeploying
        case .running: L.Admin.stateRunning
        case .stopped: L.Admin.stateStopped
        case .failed: L.Admin.stateFailed
        case .other: L.Admin.stateStopped
        }
    }

    /// The web's tone: deploying warning, running success, stopped gray, failed danger.
    var tone: Color {
        switch self {
        case .deploying: .orange
        case .running: .green
        case .failed: .red
        default: .secondary
        }
    }

    var isRunning: Bool { self == .running || self == .deploying }
}

// MARK: Allowlist

/// One entry of the deployer's allowlist: `host/owner/name@ref,ref`.
struct AllowEntry: Equatable, Identifiable {
    var repo: String
    var refs: [String]
    var wildcard: Bool

    var id: String { repo + "@" + refs.joined(separator: ",") }

    init(_ pattern: String) {
        if let at = pattern.firstIndex(of: "@") {
            repo = String(pattern[..<at])
            refs = pattern[pattern.index(after: at)...].split(separator: ",")
                .map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        } else {
            repo = pattern
            refs = []
        }
        wildcard = repo.contains("*")
    }
}

// MARK: The log

/// The tile of a log entry by its action's prefix (IA F11).
struct AuditLook: Equatable {
    var symbol: String
    var color: TileColor

    init(action: String) {
        switch true {
        case action.hasPrefix("auth."): self = .init(symbol: "key.fill", color: .gray)
        case action.hasPrefix("oauth."): self = .init(symbol: "link", color: .green)
        case action.hasPrefix("module."): self = .init(symbol: "square.grid.2x2.fill", color: .blue)
        case action.hasPrefix("account."): self = .init(symbol: "person.2.fill", color: .indigo)
        case action.hasPrefix("admin."): self = .init(symbol: "shield.lefthalf.filled", color: .orange)
        default: self = .init(symbol: "clock.fill", color: .gray)
        }
    }

    private init(symbol: String, color: TileColor) {
        self.symbol = symbol
        self.color = color
    }
}

/// Entries grouped by the local day they happened on, in the order they came.
struct AuditDay: Identifiable {
    var day: Date
    var entries: [AuditEntry]

    var id: Date { day }

    static func group(_ entries: [AuditEntry], calendar: Calendar = .current) -> [AuditDay] {
        var days: [AuditDay] = []
        for entry in entries {
            let day = calendar.startOfDay(for: entry.at)
            if let last = days.last, last.day == day {
                days[days.count - 1].entries.append(entry)
            } else {
                days.append(AuditDay(day: day, entries: [entry]))
            }
        }
        return days
    }
}

// MARK: Quotes

/// A name in the language's own quotes, as the web's `quote(name, lang)` does.
func quoted(_ name: String, locale: Locale = .current) -> String {
    let language = locale.language.languageCode?.identifier ?? "en"
    switch language {
    case "ru", "uk", "es", "it", "pt", "tr": return "«\(name)»"
    case "fr": return "«\u{202F}\(name)\u{202F}»"
    case "de": return "„\(name)“"
    case "pl", "nl": return "„\(name)”"
    default: return "“\(name)”"
    }
}

// MARK: Colours

extension TileColor {
    /// The web's tile colour (the same in light and dark).
    var color: Color {
        let rgb = lightRGB
        return Color(red: Double((rgb >> 16) & 0xFF) / 255, green: Double((rgb >> 8) & 0xFF) / 255,
                     blue: Double(rgb & 0xFF) / 255)
    }
}
