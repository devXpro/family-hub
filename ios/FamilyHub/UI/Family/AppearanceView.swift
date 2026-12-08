import SwiftUI

/// F10's choice: how the app looks, kept on this iPhone (the web keeps it per browser). «Как в системе» is the default.
enum AppearanceSetting: String, CaseIterable, Identifiable {
    case system, light, dark

    /// The `UserDefaults` key (`@AppStorage`).
    static let key = "fh.appearance"

    var id: String { rawValue }

    /// The colour scheme to force; nil follows the system.
    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }

    var title: LocalizedStringResource {
        switch self {
        case .system: L.Family.appearanceSystem
        case .light: L.Family.appearanceLight
        case .dark: L.Family.appearanceDark
        }
    }
}

/// F10 «Оформление»: a checkmark list that applies at once.
struct AppearanceView: View {
    @AppStorage(AppearanceSetting.key) private var stored = AppearanceSetting.system.rawValue

    var body: some View {
        List {
            Section {
                ForEach([AppearanceSetting.dark, .light, .system]) { setting in
                    Button { stored = setting.rawValue } label: {
                        HStack {
                            Text(setting.title).foregroundStyle(.primary)
                            Spacer()
                            if stored == setting.rawValue {
                                Image(systemName: "checkmark")
                                    .font(.body.weight(.semibold))
                                    .foregroundStyle(.tint)
                                    .accessibilityHidden(true)
                            }
                        }
                        .contentShape(.rect)
                    }
                    .foregroundStyle(.primary)
                    .accessibilityAddTraits(stored == setting.rawValue ? .isSelected : [])
                }
            }
        }
        .navigationTitle(Text(L.Family.appearance))
        .navigationBarTitleDisplayMode(.inline)
    }
}
