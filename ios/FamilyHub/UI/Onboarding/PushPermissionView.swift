import SwiftUI

/// «Уведомления и звонки»: shown once, after the app first connects to a hub that sends pushes (and once for the hubs
/// already connected when this version starts). «Разрешить» asks the system, then registers this iPhone everywhere;
/// «Не сейчас» registers nothing, and Семья → «Уведомления и звонки» offers it later. Never shown again on its own.
struct PushPermissionView: View {
    @Environment(AppModel.self) private var model
    @State private var busy = false

    var body: some View {
        OnboardingPage {
            HaloIcon(symbol: "bell.badge.fill")
            OnboardingHeading(title: Text(L.Push.title), text: Text(L.Push.promptText))
            Text(L.Push.promptFooter)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        } buttons: {
            PrimaryButton(title: L.Push.allow, busy: busy) {
                busy = true
                Task {
                    await model.push.allow()
                    busy = false
                }
            }
            Button { model.push.notNow() } label: {
                Text(L.Push.notNow)
                    .font(.headline)
                    .frame(maxWidth: .infinity, minHeight: 30)
            }
            .buttonStyle(.glass)
            .controlSize(.large)
            .disabled(busy)
        }
        .interactiveDismissDisabled()
    }
}
