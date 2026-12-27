import Foundation
import HubKit
import Observation

/// The «Ресурсы» page's reads: the server and the containers every 2 s while a live section shows (with the history on
/// «Модули»), the disk on open and every 60 s. A read that fails keeps what is on screen; the first one shows its
/// error (the deployer's 503 says so in words of its own).
@Observable
@MainActor
final class ResourcesModel {
    var tab: ResTab
    private(set) var resources: ServerResources?
    private(set) var resourcesError: (any Error)?
    private(set) var disk: DiskUsage?
    private(set) var diskError: (any Error)?
    private(set) weak var hub: ActiveHub?
    /// Told every answer, so the Admin row says what the page saw last.
    var onResources: ((ServerResources) -> Void)?

    init(tab: ResTab = .overview) {
        self.tab = tab
    }

    func bind(_ hub: ActiveHub) { self.hub = hub }

    /// The hub answered that its deployer is down (`503 deployer_unavailable`).
    static func isUnavailable(_ error: (any Error)?) -> Bool {
        guard let error = error as? HubError else { return false }
        return error.status == 503 || error.code == HubErrorCode(wire: "deployer_unavailable")
    }

    func refreshResources() async {
        guard let hub else { return }
        let history = tab == .modules
        do {
            let fresh = try await hub.call { try await $0.resources(history: history) }
            resources = fresh
            resourcesError = nil
            onResources?(fresh)
        } catch is CancellationError {
        } catch {
            resourcesError = error
        }
    }

    func refreshDisk() async {
        guard let hub else { return }
        do {
            let fresh = try await hub.call { try await $0.resourcesDisk() }
            if fresh != disk { disk = fresh }
            diskError = nil
        } catch is CancellationError {
        } catch {
            diskError = error
        }
    }

    /// Polls while the section shows: every 2 s for the live ones, the disk every 60 s (both on «Обзор», which shows the
    /// disk's line). Ends when its task is cancelled.
    func poll(active: @escaping @MainActor () -> Bool) async {
        let live = tab.isLive
        let needsDisk = tab != .modules
        if live { await refreshResources() }
        if needsDisk { await refreshDisk() }
        var lastDisk = Date.now
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(live ? 2 : 60))
            guard !Task.isCancelled else { return }
            guard active() else { continue }
            if live { await refreshResources() }
            if needsDisk, Date.now.timeIntervalSince(lastDisk) >= 59 {
                lastDisk = .now
                await refreshDisk()
            }
        }
    }

    /// The module's name as the admin pages show it, else its id.
    static func name(_ id: String, in store: AdminStore) -> String {
        store.module(id)?.shownName ?? id
    }
}

/// «Освободить место» (A-p-6 → A-p-7): the sheet's question, the step-up, the job, the result. A cancelled Face ID
/// goes back to the question and says nothing; `409 busy` says a clean-up or an install runs; another error is shown
/// and the question stays.
@Observable
@MainActor
final class CleanFlow {
    enum Phase: Equatable {
        /// The question with what goes.
        case confirm
        /// Face ID and the hub's answer.
        case starting
        /// The job runs.
        case running(String)
        /// The job ended well.
        case done
        /// The job failed (its view says where).
        case failed
    }

    private(set) var phase: Phase
    /// A refusal to show in the sheet (`409 busy` in words, or the hub's error).
    var problem: String?

    init(job: String? = nil) {
        phase = job.map { .running($0) } ?? .confirm
    }

    /// «Освободить»: the step-up with the size in its words, then the job.
    func start(on hub: ActiveHub, size: String) async {
        guard phase == .confirm else { return }
        problem = nil
        phase = .starting
        do {
            let id = try await hub.call(stepUp: L.Res.cleanStepUp(size)) { try await $0.cleanDisk() }
            phase = .running(id)
        } catch is CancellationError {
            phase = .confirm
        } catch let error as HubError where error.status == 409 {
            phase = .confirm
            problem = String(localized: L.Res.cleanBusy)
        } catch {
            phase = .confirm
            problem = ErrorWords.text(for: error)
        }
    }

    /// The job ended.
    func ended(_ job: Job) {
        phase = job.state == .succeeded ? .done : .failed
    }

    /// The sheet's swipe and ✕ wait while Face ID or the hub are asked.
    var busy: Bool { phase == .starting }
}
