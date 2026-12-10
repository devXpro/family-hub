import SwiftUI

/// The watch's one screen: each hub of the iPhone with whether its calls ring here (or what is missing: the iPhone
/// app), one line when the hubs' alerts cannot show here, and the last call. No tabs and no settings: «Звонить на это
/// устройство» for «Apple Watch» is on the iPhone's «Уведомления и звонки».
struct StatusView: View {
    let model: WatchAppModel
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        NavigationStack {
            List {
                hubs
                lastCall
            }
            .navigationTitle(Text(verbatim: "Family Hub"))
        }
        // On screen: asked once, then checked again (the person may have changed it in Settings meanwhile).
        .task(id: model.registration.alertsWanted) { await model.checkNotifications() }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await model.checkNotifications() } }
        }
    }

    @ViewBuilder private var hubs: some View {
        let hubs = model.registration.hubs
        Section {
            if hubs.isEmpty {
                Text(WatchWords.noHubs)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(hubs) { hub in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(verbatim: hub.name)
                            .font(.headline)
                        Label {
                            Text(words(hub.state))
                        } icon: {
                            Image(systemName: symbol(hub.state))
                        }
                        .font(.footnote)
                        .foregroundStyle(hub.state == .on ? Color.green : Color.secondary)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        } footer: {
            if model.notificationsOff {
                Label {
                    Text(WatchWords.notificationsOff)
                } icon: {
                    Image(systemName: "bell.slash")
                }
                .font(.footnote)
            }
        }
    }

    @ViewBuilder private var lastCall: some View {
        Section {
            if let call = model.lastCall {
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: call.caller)
                        .font(.headline)
                    Text(words(call.outcome))
                        .font(.footnote)
                        .foregroundStyle(call.outcome == .missed ? Color.red : Color.secondary)
                    Text(call.at, format: .dateTime.day().month().hour().minute())
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
            } else {
                Text(WatchWords.noCalls)
                    .foregroundStyle(.secondary)
            }
        } header: {
            Text(WatchWords.lastCall)
        }
    }

    private func words(_ state: WatchRegistration.HubStatus.State) -> LocalizedStringResource {
        switch state {
        case .on: WatchWords.stateOn
        case .waiting: WatchWords.stateWaiting
        case .phoneOff: WatchWords.statePhoneOff
        case .watchOff: WatchWords.stateWatchOff
        }
    }

    private func symbol(_ state: WatchRegistration.HubStatus.State) -> String {
        switch state {
        case .on: "phone.fill"
        case .waiting: "iphone"
        case .phoneOff, .watchOff: "phone.down.fill"
        }
    }

    private func words(_ outcome: CallOutcome) -> LocalizedStringResource {
        switch outcome {
        case .answered: WatchWords.answered
        case .declined: WatchWords.declined
        case .missed: WatchWords.missed
        case .answeredElsewhere: WatchWords.answeredElsewhere
        case .declinedElsewhere: WatchWords.declinedElsewhere
        }
    }
}
