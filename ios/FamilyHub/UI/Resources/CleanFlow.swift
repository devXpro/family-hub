import Foundation
import HubKit
import Observation

/// «Освободить место» (A-p-6 → A-p-7): the sheet's question, the step-up, the job, the result. A cancelled Face ID
/// goes back to the question and says nothing; `409 busy` says a clean-up or an install runs; another error is shown
/// and the question stays.
@Observable
@MainActor
final class CleanFlow {
    private let hub: ActiveHub
    /// The clean-up that runs, or ran; nil while the sheet asks.
    private(set) var job: JobModel?
    /// Face ID, the hub's answer and the job's first state are waited for: the sheet's swipe and ✕ wait too.
    private(set) var busy = false
    /// A refusal to show in the sheet (`409 busy` in words, or the hub's error).
    private(set) var problem: String?

    /// - Parameter job: a clean-up that runs already.
    init(hub: ActiveHub, job: String? = nil) {
        self.hub = hub
        self.job = job.map(follow)
    }

    /// «Освободить»: the step-up with the size in its words, then the job. The question stays until the job's steps are
    /// known, so they take its place at once.
    func start(size: String) async {
        guard job == nil, !busy else { return }
        problem = nil
        busy = true
        defer { busy = false }
        do {
            let started = follow(try await hub.call(stepUp: L.Res.cleanStepUp(size)) { try await $0.cleanDisk() })
            await started.read(on: hub)
            job = started
            // The card behind the sheet says that it runs.
            Task { await readDisk() }
        } catch is CancellationError {
        } catch let error as HubError where error.status == 409 {
            problem = String(localized: L.Res.cleanBusy)
        } catch {
            problem = ErrorWords.text(for: error)
        }
    }

    /// The job's model: when it ends the disk is read first, so the card behind the sheet says the same.
    private func follow(_ id: String) -> JobModel {
        let model = JobModel(id: id)
        model.onEnd = { [weak self] _ in await self?.readDisk() }
        return model
    }

    private func readDisk() async { await hub.data.refresh(.resources, maxAge: .zero) }
}
