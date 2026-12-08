import Foundation
import HubKit
import Network
import Observation

/// What the system says about the network (G2): an `NWPathMonitor` as an observable flag. Fakes and tests drive it by
/// hand with `set(online:)`; only `live()` starts the real monitor.
@Observable
@MainActor
final class NetworkMonitor {
    /// The device has a usable network path.
    private(set) var isOnline = true

    @ObservationIgnored private var monitor: NWPathMonitor?

    init() {}

    /// The real monitor, already running.
    static func live() -> NetworkMonitor {
        let network = NetworkMonitor()
        network.start()
        return network
    }

    func start() {
        guard monitor == nil else { return }
        let monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { [weak self] path in
            let online = path.status == .satisfied
            Task { @MainActor in self?.set(online: online) }
        }
        monitor.start(queue: DispatchQueue(label: "familyhub.network"))
        self.monitor = monitor
    }

    func set(online: Bool) {
        if isOnline != online { isOnline = online }
    }
}

/// The retry schedule of the offline states (IA G3): 2, 5 and 10 s, then every 30 s.
enum RetrySchedule {
    static let delays: [Duration] = [.seconds(2), .seconds(5), .seconds(10)]
    static let steady: Duration = .seconds(30)

    static func delay(attempt: Int) -> Duration { attempt < delays.count ? delays[attempt] : steady }
}

/// Whether the active hub can be reached (G2, G3), and how it gets back: the banner reads `problem`; `failed` and
/// `succeeded` come from every call through `ActiveHub.call`; the retry schedule is 2, 5 and 10 s, then every 30 s, and
/// a retry also runs at once when the network returns and when the app comes back to the foreground.
@Observable
@MainActor
final class HubConnection {
    enum Problem: Equatable {
        /// The iPhone has no network (G2).
        case deviceOffline
        /// The network is there but the hub does not answer (G3).
        case hubUnreachable
    }

    /// What is wrong now; nil while the hub answers.
    private(set) var problem: Problem?
    /// A retry is running.
    private(set) var isRetrying = false
    /// Grows each time the hub answers again after a problem: the screens read their data again.
    private(set) var recoveries = 0

    /// Is the hub there? Discovery needs no session, so it works whatever the person's state.
    @ObservationIgnored var probe: () async -> Bool = { false }
    @ObservationIgnored var onRecovery: () -> Void = {}

    @ObservationIgnored private let delays: [Duration]
    @ObservationIgnored private let steady: Duration
    @ObservationIgnored private var deviceOnline = true
    @ObservationIgnored private var loop: Task<Void, Never>?

    init(delays: [Duration] = RetrySchedule.delays, steady: Duration = RetrySchedule.steady) {
        self.delays = delays
        self.steady = steady
    }

    /// A call could not reach the hub.
    func failed(_ error: HubError) {
        guard error.isConnectivity else { return }
        problem = error.code == .offline || !deviceOnline ? .deviceOffline : .hubUnreachable
        if loop == nil, deviceOnline { startLoop(immediately: false) }
    }

    /// A call got an answer.
    func succeeded() {
        guard problem != nil else { return }
        recovered()
    }

    /// The network came or went.
    func networkChanged(online: Bool) {
        deviceOnline = online
        if !online {
            problem = .deviceOffline
            loop?.cancel()
            loop = nil
            isRetrying = false
        } else if problem != nil {
            retryNow()
        }
    }

    /// «Повторить», the foreground, a network change: try at once, then go on with the schedule.
    func retryNow() {
        guard problem != nil else { return }
        startLoop(immediately: true)
    }

    private func startLoop(immediately: Bool) {
        loop?.cancel()
        loop = Task { [weak self] in
            var attempt = 0
            var waits = !immediately
            while !Task.isCancelled {
                guard let self else { return }
                if waits {
                    let delay = attempt < delays.count ? delays[attempt] : steady
                    attempt += 1
                    try? await Task.sleep(for: delay)
                    if Task.isCancelled { return }
                }
                waits = true
                isRetrying = true
                let answered = await probe()
                if Task.isCancelled { return }
                isRetrying = false
                if answered {
                    recovered()
                    return
                }
                // Without a network the next try waits for the network's return (`networkChanged`).
                if !deviceOnline {
                    loop = nil
                    return
                }
            }
        }
    }

    private func recovered() {
        loop?.cancel()
        loop = nil
        isRetrying = false
        problem = nil
        recoveries += 1
        onRecovery()
    }
}
