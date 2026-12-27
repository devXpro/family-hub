import Foundation

/// A module's state in the deployer.
public enum ModuleState: Sendable, Hashable, Codable {
    case deploying, running, stopped, failed
    case other(String)

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        switch s {
        case "deploying": self = .deploying
        case "running": self = .running
        case "stopped": self = .stopped
        case "failed": self = .failed
        default: self = .other(s)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wire)
    }

    public var wire: String {
        switch self {
        case .deploying: "deploying"
        case .running: "running"
        case .stopped: "stopped"
        case .failed: "failed"
        case .other(let s): s
        }
    }
}

/// Which families see a module: all, or the listed account ids.
public struct Visibility: Sendable, Hashable, Codable {
    public var all: Bool
    public var accounts: [String]

    public init(all: Bool, accounts: [String] = []) {
        self.all = all
        self.accounts = accounts
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        all = try c.decode(Bool.self, forKey: .all)
        accounts = try c.decodeList([String].self, forKey: .accounts)
    }
}

/// `GET /api/admin/modules`: an installed module.
public struct AdminModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var version: String
    public var repo: String
    public var path: String
    public var commit: String
    /// The release tag `vX.Y.Z` the running version was deployed by.
    public var tag: String?
    public var state: ModuleState
    public var deployedAt: Date
    public var visibility: Visibility
    /// How many families have it on.
    public var enabledIn: Int
    /// The secret names its manifest declares, never the values.
    public var secrets: [String]
    /// The manifest's tab title per language, empty for a module without a tab: its name as the tab shows it.
    public var title: [String: String]

    enum CodingKeys: String, CodingKey {
        case id, name, version, repo, path, commit, tag, state, visibility, secrets, title
        case deployedAt = "deployed_at"
        case enabledIn = "enabled_in"
    }

    public init(id: String, name: String, version: String, repo: String, path: String, commit: String,
                tag: String? = nil, state: ModuleState, deployedAt: Date, visibility: Visibility, enabledIn: Int,
                secrets: [String] = [], title: [String: String] = [:]) {
        self.id = id
        self.name = name
        self.version = version
        self.repo = repo
        self.path = path
        self.commit = commit
        self.tag = tag
        self.state = state
        self.deployedAt = deployedAt
        self.visibility = visibility
        self.enabledIn = enabledIn
        self.secrets = secrets
        self.title = title
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        version = try c.decode(String.self, forKey: .version)
        repo = try c.decode(String.self, forKey: .repo)
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? ""
        commit = try c.decode(String.self, forKey: .commit)
        tag = try c.decodeIfPresent(String.self, forKey: .tag)
        state = try c.decode(ModuleState.self, forKey: .state)
        deployedAt = try c.decode(Date.self, forKey: .deployedAt)
        visibility = try c.decode(Visibility.self, forKey: .visibility)
        enabledIn = try c.decodeCount(forKey: .enabledIn)
        secrets = try c.decodeList([String].self, forKey: .secrets)
        title = try c.decodeIfPresent([String: String].self, forKey: .title) ?? [:]
    }

    /// Its name as its tab shows it in `language` (ModuleTab.label), else the manifest's name.
    public func displayName(_ language: String) -> String {
        let label = ModuleTab(title: title, icon: "").label(language)
        return label.isEmpty ? name : label
    }
}

/// `GET /api/admin/modules/kept`: a module removed with its data kept, and how many families still hold it.
public struct KeptModule: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var keptIn: Int

    enum CodingKeys: String, CodingKey {
        case id
        case keptIn = "kept_in"
    }

    public init(id: String, keptIn: Int) {
        self.id = id
        self.keptIn = keptIn
    }
}

/// A release check's verdict.
public enum ReleaseState: Sendable, Hashable, Codable {
    /// A newer release exists.
    case update
    /// The running version is the latest release.
    case latest
    /// The repo has no release tags.
    case noReleases
    /// The deployer could not read the repo.
    case unknown
    case other(String)

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        switch s {
        case "update": self = .update
        case "latest": self = .latest
        case "no_releases": self = .noReleases
        case "unknown": self = .unknown
        default: self = .other(s)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .update: try c.encode("update")
        case .latest: try c.encode("latest")
        case .noReleases: try c.encode("no_releases")
        case .unknown: try c.encode("unknown")
        case .other(let s): try c.encode(s)
        }
    }
}

/// One version of a module in a release check.
public struct ReleaseRef: Sendable, Hashable, Codable {
    public var commit: String
    public var tag: String?
    /// The installed manifest's version, or `X.Y.Z` of a release.
    public var version: String?
    /// For a repo without release tags: the allowed branch whose head the commit is.
    public var branch: String?
    /// The release's page.
    public var url: String?

    public init(commit: String, tag: String? = nil, version: String? = nil, branch: String? = nil, url: String? = nil) {
        self.commit = commit
        self.tag = tag
        self.version = version
        self.branch = branch
        self.url = url
    }
}

/// `GET /api/admin/modules/{id}/release`.
public struct ModuleRelease: Sendable, Hashable, Codable {
    public var module: String
    public var state: ReleaseState
    public var update: Bool
    public var installed: ReleaseRef
    public var latest: ReleaseRef?
    /// Why the state is unknown.
    public var message: String?
    public var checkedAt: Date?

    enum CodingKeys: String, CodingKey {
        case module, state, update, installed, latest, message
        case checkedAt = "checked_at"
    }

    public init(module: String, state: ReleaseState, update: Bool, installed: ReleaseRef, latest: ReleaseRef? = nil,
                message: String? = nil, checkedAt: Date? = nil) {
        self.module = module
        self.state = state
        self.update = update
        self.installed = installed
        self.latest = latest
        self.message = message
        self.checkedAt = checkedAt
    }
}

/// A job's state.
public enum JobState: Sendable, Hashable, Codable {
    case queued, running, succeeded, failed
    case other(String)

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        self = JobState(wire: s)
    }

    public init(wire s: String) {
        switch s {
        case "queued": self = .queued
        case "running": self = .running
        case "succeeded": self = .succeeded
        case "failed": self = .failed
        default: self = .other(s)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wire)
    }

    public var wire: String {
        switch self {
        case .queued: "queued"
        case .running: "running"
        case .succeeded: "succeeded"
        case .failed: "failed"
        case .other(let s): s
        }
    }

    /// The job ended, well or not.
    public var isDone: Bool { self == .succeeded || self == .failed }
}

/// A step of a deployer job.
public struct JobStep: Sendable, Hashable, Codable {
    public var name: String
    /// The step's state, in the job's words (`queued`, `running`, `succeeded`, `failed`).
    public var state: JobState
    public var detail: String?

    public init(name: String, state: JobState, detail: String? = nil) {
        self.name = name
        self.state = state
        self.detail = detail
    }
}

/// A deployer job (`GET /api/admin/jobs/{id}`, and the answer of every deployer write).
public struct Job: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var module: String
    /// "deploy", "rollback", "start", "stop", "remove", "wipe".
    public var kind: String
    public var state: JobState
    public var steps: [JobStep]
    /// The build and check output, secrets redacted.
    public var logTail: String
    public var startedAt: Date
    public var finishedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, module, kind, state, steps
        case logTail = "log_tail"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
    }

    public init(id: String, module: String, kind: String, state: JobState, steps: [JobStep], logTail: String = "",
                startedAt: Date, finishedAt: Date? = nil) {
        self.id = id
        self.module = module
        self.kind = kind
        self.state = state
        self.steps = steps
        self.logTail = logTail
        self.startedAt = startedAt
        self.finishedAt = finishedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        module = try c.decode(String.self, forKey: .module)
        kind = try c.decode(String.self, forKey: .kind)
        state = try c.decode(JobState.self, forKey: .state)
        steps = try c.decodeList([JobStep].self, forKey: .steps)
        logTail = try c.decodeIfPresent(String.self, forKey: .logTail) ?? ""
        startedAt = try c.decode(Date.self, forKey: .startedAt)
        finishedAt = try c.decodeIfPresent(Date.self, forKey: .finishedAt)
    }

    /// The job ended, well or not.
    public var isDone: Bool { state.isDone }
}

/// A tool a module serves.
public struct ManifestTool: Sendable, Hashable, Codable {
    public var name: String
    public var title: String
    public var description: String?
    /// "read" or "write".
    public var access: String

    public init(name: String, title: String, description: String? = nil, access: String) {
        self.name = name
        self.title = title
        self.description = description
        self.access = access
    }
}

/// A setup field as the manifest declares it.
public struct ManifestSetupField: Sendable, Hashable, Codable {
    public var key: String
    public var label: LocalizedText
    public var type: SetupFieldType
    public var required: Bool
    public var step: String?

    public init(key: String, label: LocalizedText, type: SetupFieldType, required: Bool = false, step: String? = nil) {
        self.key = key
        self.label = label
        self.type = type
        self.required = required
        self.step = step
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decode(LocalizedText.self, forKey: .label)
        type = try c.decode(SetupFieldType.self, forKey: .type)
        required = try c.decodeIfPresent(Bool.self, forKey: .required) ?? false
        step = try c.decodeIfPresent(String.self, forKey: .step)
    }
}

/// A module's manifest (`contract.Manifest`) as the deployer's plan shows it.
public struct Manifest: Sendable, Hashable, Codable {
    public struct HTTP: Sendable, Hashable, Codable {
        public var port: Int
        public var health: String
        public var mcp: String

        public init(port: Int, health: String, mcp: String) {
            self.port = port
            self.health = health
            self.mcp = mcp
        }
    }

    public struct Storage: Sendable, Hashable, Codable {
        public var volume: Bool
        public var database: String?

        public init(volume: Bool, database: String? = nil) {
            self.volume = volume
            self.database = database
        }
    }

    public struct Process: Sendable, Hashable, Codable {
        public var command: [String]

        public init(command: [String]) { self.command = command }
    }

    public struct Limits: Sendable, Hashable, Codable {
        public var memory: String?
        public var cpus: Double?
        public var pids: Int?

        public init(memory: String? = nil, cpus: Double? = nil, pids: Int? = nil) {
            self.memory = memory
            self.cpus = cpus
            self.pids = pids
        }
    }

    public var contract: Int
    public var id: String
    public var name: String
    public var description: String
    public var version: String
    public var http: HTTP
    public var tools: [ManifestTool]
    public var processes: [String: Process]
    public var storage: Storage
    public var egress: [String]
    public var setup: [ManifestSetupField]
    public var setupScope: SetupScope
    public var setupSteps: [SetupStep]
    public var setupErrors: [String: LocalizedText]
    public var personDelete: Bool
    public var secrets: [String]
    public var limits: Limits?

    enum CodingKeys: String, CodingKey {
        case contract, id, name, description, version, http, tools, processes, storage, egress, setup, secrets, limits
        case setupScope = "setup_scope"
        case setupSteps = "setup_steps"
        case setupErrors = "setup_errors"
        case personDelete = "person_delete"
    }

    public init(contract: Int = 1, id: String, name: String, description: String, version: String,
                http: HTTP = HTTP(port: 8080, health: "/healthz", mcp: "/mcp"), tools: [ManifestTool] = [],
                processes: [String: Process] = [:], storage: Storage = Storage(volume: false), egress: [String] = [],
                setup: [ManifestSetupField] = [], setupScope: SetupScope = .account, setupSteps: [SetupStep] = [],
                setupErrors: [String: LocalizedText] = [:], personDelete: Bool = false, secrets: [String] = [],
                limits: Limits? = nil) {
        self.contract = contract
        self.id = id
        self.name = name
        self.description = description
        self.version = version
        self.http = http
        self.tools = tools
        self.processes = processes
        self.storage = storage
        self.egress = egress
        self.setup = setup
        self.setupScope = setupScope
        self.setupSteps = setupSteps
        self.setupErrors = setupErrors
        self.personDelete = personDelete
        self.secrets = secrets
        self.limits = limits
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        contract = try c.decodeIfPresent(Int.self, forKey: .contract) ?? 0
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? ""
        http = try c.decodeIfPresent(HTTP.self, forKey: .http) ?? HTTP(port: 0, health: "", mcp: "")
        tools = try c.decodeList([ManifestTool].self, forKey: .tools)
        processes = try c.decodeIfPresent([String: Process].self, forKey: .processes) ?? [:]
        storage = try c.decodeIfPresent(Storage.self, forKey: .storage) ?? Storage(volume: false)
        egress = try c.decodeList([String].self, forKey: .egress)
        setup = try c.decodeList([ManifestSetupField].self, forKey: .setup)
        setupScope = try c.decodeIfPresent(SetupScope.self, forKey: .setupScope) ?? .account
        setupSteps = try c.decodeList([SetupStep].self, forKey: .setupSteps)
        setupErrors = try c.decodeIfPresent([String: LocalizedText].self, forKey: .setupErrors) ?? [:]
        personDelete = try c.decodeIfPresent(Bool.self, forKey: .personDelete) ?? false
        secrets = try c.decodeList([String].self, forKey: .secrets)
        limits = try c.decodeIfPresent(Limits.self, forKey: .limits)
    }
}

/// A finding of the deployer's check of a module.
public struct Problem: Sendable, Hashable, Codable {
    public var code: String
    public var message: String
    /// The module cannot be deployed.
    public var fatal: Bool

    public init(code: String, message: String, fatal: Bool) {
        self.code = code
        self.message = message
        self.fatal = fatal
    }
}

/// `POST /api/admin/modules/plan`: the request.
public struct PlanRequest: Sendable, Hashable, Codable {
    /// "github.com/owner/name".
    public var repo: String
    /// A branch, a tag or a 40-character commit.
    public var ref: String
    /// The module's directory: always "" (a module is its repo's root).
    public var path: String

    public init(repo: String, ref: String, path: String = "") {
        self.repo = repo
        self.ref = ref
        self.path = path
    }
}

/// `POST /api/admin/modules/plan`: what the deployer found.
public struct PlanResponse: Sendable, Hashable, Codable {
    /// The repo matches the allowlist.
    public var allowed: Bool
    public var commit: String
    /// The ref, when it is a release tag.
    public var tag: String?
    public var manifest: Manifest
    public var problems: [Problem]

    public init(allowed: Bool, commit: String, tag: String? = nil, manifest: Manifest, problems: [Problem]) {
        self.allowed = allowed
        self.commit = commit
        self.tag = tag
        self.manifest = manifest
        self.problems = problems
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        allowed = try c.decode(Bool.self, forKey: .allowed)
        commit = try c.decodeIfPresent(String.self, forKey: .commit) ?? ""
        tag = try c.decodeIfPresent(String.self, forKey: .tag)
        manifest = try c.decode(Manifest.self, forKey: .manifest)
        problems = try c.decodeList([Problem].self, forKey: .problems)
    }
}

/// `POST /api/admin/modules/{id}/deploy`.
public struct DeployRequest: Sendable, Hashable, Codable {
    public var repo: String
    /// The 40-character commit the plan answered.
    public var commit: String
    /// The release tag, when the plan named one.
    public var tag: String?
    public var path: String
    /// Manifest secrets to set or replace; never returned.
    public var secrets: [String: String]?

    public init(repo: String, commit: String, tag: String? = nil, path: String = "", secrets: [String: String]? = nil) {
        self.repo = repo
        self.commit = commit
        self.tag = tag
        self.path = path
        self.secrets = secrets
    }
}

/// What `DELETE /api/admin/modules/{id}` does with the families' data.
public enum ModuleDataChoice: String, Sendable, Hashable {
    /// Keep it: the module can come back to it.
    case keep
    /// Erase it.
    case wipe
}

/// `GET /api/admin/allowlist`: the repos the deployer may install.
public struct Allowlist: Sendable, Hashable, Codable {
    /// `host/owner/name[@ref,ref]`.
    public var patterns: [String]

    public init(patterns: [String]) { self.patterns = patterns }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        patterns = try c.decodeList([String].self, forKey: .patterns)
    }
}

/// What an alert is about (`GET /api/admin/alerts`' `kind`).
public enum AlertKind: Sendable, Hashable, Codable {
    /// A module unhealthy for a family or, without `account`, not answering at all (an alert without `kind` too).
    case module
    /// A container at 90 % or more of its own memory limit for 3 minutes (the «Ресурсы» page).
    case memory
    /// The server's disk under 10 % free.
    case disk
    /// A kind of a newer hub.
    case other(String)

    public init(wire: String) {
        switch wire {
        case "", "module": self = .module
        case "memory": self = .memory
        case "disk": self = .disk
        default: self = .other(wire)
        }
    }

    public var wire: String {
        switch self {
        case .module: "module"
        case .memory: "memory"
        case .disk: "disk"
        case .other(let s): s
        }
    }

    public init(from decoder: Decoder) throws {
        self.init(wire: try decoder.singleValueContainer().decode(String.self))
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wire)
    }

    /// A resource alert: it puts the red dot on «Ресурсы».
    public var isResource: Bool { self == .memory || self == .disk }
}

/// `GET /api/admin/alerts`: a module unhealthy for a family or, without `account`, not answering at all; or a resource
/// alert (`kind` memory or disk), which never names a person or a family, only sizes.
public struct ModuleAlert: Sendable, Hashable, Codable {
    public var kind: AlertKind
    /// The module; empty for a disk alert.
    public var module: String
    public var account: String?
    public var since: Date
    /// A memory alert: the container's role (`ContainerRole`'s wire word), its name and its share of its own limit.
    public var role: String?
    public var container: String?
    public var percent: Int?
    /// A disk alert: the disk's free share.
    public var freePercent: Int?

    enum CodingKeys: String, CodingKey {
        case kind, module, account, since, role, container, percent
        case freePercent = "free_percent"
    }

    public init(kind: AlertKind = .module, module: String, account: String? = nil, since: Date, role: String? = nil,
                container: String? = nil, percent: Int? = nil, freePercent: Int? = nil) {
        self.kind = kind
        self.module = module
        self.account = account
        self.since = since
        self.role = role
        self.container = container
        self.percent = percent
        self.freePercent = freePercent
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decodeIfPresent(AlertKind.self, forKey: .kind) ?? .module
        module = try c.decodeIfPresent(String.self, forKey: .module) ?? ""
        account = try c.decodeIfPresent(String.self, forKey: .account)
        since = try c.decode(Date.self, forKey: .since)
        role = try c.decodeIfPresent(String.self, forKey: .role)
        container = try c.decodeIfPresent(String.self, forKey: .container)
        percent = try c.decodeIfPresent(Double.self, forKey: .percent).map { Int($0.rounded()) }
        freePercent = try c.decodeIfPresent(Double.self, forKey: .freePercent).map { Int($0.rounded()) }
    }
}

/// `GET` and `PUT /api/admin/alerts/telegram`: never the token, only whether one is set.
public struct TelegramSettings: Sendable, Hashable, Codable {
    public var chatID: String
    public var tokenSet: Bool
    /// The module ids the hub watches, sorted.
    public var watched: [String]

    enum CodingKeys: String, CodingKey {
        case watched
        case chatID = "chat_id"
        case tokenSet = "token_set"
    }

    public init(chatID: String, tokenSet: Bool, watched: [String]) {
        self.chatID = chatID
        self.tokenSet = tokenSet
        self.watched = watched
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        chatID = try c.decodeIfPresent(String.self, forKey: .chatID) ?? ""
        tokenSet = try c.decodeIfPresent(Bool.self, forKey: .tokenSet) ?? false
        watched = try c.decodeList([String].self, forKey: .watched)
    }
}

/// `PUT /api/admin/alerts/telegram`: a nil field stays; for `chatID` and `token` "" clears and a value replaces;
/// `watched` replaces the list.
public struct TelegramUpdate: Sendable, Hashable, Encodable {
    public var chatID: String?
    /// The bot token. Never log it.
    public var token: String?
    public var watched: [String]?

    enum CodingKeys: String, CodingKey {
        case token, watched
        case chatID = "chat_id"
    }

    public init(chatID: String? = nil, token: String? = nil, watched: [String]? = nil) {
        self.chatID = chatID
        self.token = token
        self.watched = watched
    }
}
