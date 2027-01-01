import HubKit
import SwiftUI
import UIKit
import UniformTypeIdentifiers

// The hub's generic tab elements (docs/CONTRACT.md "Tabs", the UI-0 interface): their colours, the one tinted button,
// the no-hyphenation rule and the copy feedback. Nothing here names a module: every element is drawn from contract
// fields only.

extension Color {
    /// A colour of the hub's tables by its light and dark hex (0xRRGGBB), never a system colour (iD3).
    static func hub(light: UInt32, dark: UInt32, lightAlpha: CGFloat = 1, darkAlpha: CGFloat = 1) -> Color {
        Color(UIColor { traits in
            let isDark = traits.userInterfaceStyle == .dark
            let hex = isDark ? dark : light
            return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                           blue: CGFloat(hex & 0xFF) / 255, alpha: isDark ? darkAlpha : lightAlpha)
        })
    }

    /// A symbol's own tint (`TabIcons.tints`).
    static func tint(_ tint: TabTint) -> Color { hub(light: tint.light, dark: tint.dark) }

    /// The web's `--accent-tinted`: the words and glyphs of a tinted button and of the accent badge (at least 4.5:1 on
    /// the tint).
    static let accentTinted = hub(light: 0x005BB5, dark: 0x64B0FF)
    /// The web's `--accent-tint`: the accent at 12 % in light, 18 % in dark.
    static let accentTint = hub(light: 0x0066CC, dark: 0x0A84FF, lightAlpha: 0.12, darkAlpha: 0.18)
    /// The red pair of a destructive tinted button.
    static let dangerTint = hub(light: 0xFF3B30, dark: 0xFF453A, lightAlpha: 0.12, darkAlpha: 0.18)
    /// The web's `--danger`, the red of a danger glyph.
    static let danger = hub(light: 0xFF3B30, dark: 0xFF453A)
}

extension View {
    /// No hyphenation (iD5, R5): status and error lines, footers, questions, popovers. SwiftUI hyphenates by the
    /// typesetting language; an English one has no rules for Cyrillic words, so lines break between words only. Inside
    /// a popover it must be set on the text itself: the popover's hosting does not take it from a container.
    func noHyphenation() -> some View {
        typesettingLanguage(Locale.Language(identifier: "en"))
    }
}

/// iD4: the one tinted button of both platforms: the accent tint over the surface, the label in `accentTinted`, no rim or
/// glass, the glyph at the label's text size, at least 44 pt tall; `danger` takes the red pair. Disabled: a grey fill
/// under the tertiary label.
struct HubTintedButtonStyle: ButtonStyle {
    var danger = false
    /// The button takes its container's width.
    var fill = false
    var height: CGFloat = 44

    func makeBody(configuration: Configuration) -> some View {
        HubTintedButtonBody(configuration: configuration, danger: danger, fill: fill, height: height)
    }
}

private struct HubTintedButtonBody: View {
    let configuration: ButtonStyleConfiguration
    let danger: Bool
    let fill: Bool
    let height: CGFloat
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.drawsBars) private var drawsBars

    /// A button's place is grey, as a button that waits.
    private var enabled: Bool { isEnabled && !drawsBars }

    var body: some View {
        configuration.label
            .labelStyle(.titleAndIcon)
            .multilineTextAlignment(.center)
            .foregroundStyle(enabled ? (danger ? Color.dangerText : Color.accentTinted) : Color(.tertiaryLabel))
            .padding(.horizontal, 16)
            .padding(.vertical, 6)
            .frame(maxWidth: fill ? .infinity : nil, minHeight: height)
            .background(enabled ? (danger ? Color.dangerTint : Color.accentTint) : Color(.tertiarySystemFill),
                        in: Capsule())
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.6 : 1)
    }
}

/// iD4's filled button: the exact `--accent-fill` (`AccentFill`) under white words, at least 44 pt tall. Disabled: the
/// same grey look as the tinted one.
struct HubFilledButtonStyle: ButtonStyle {
    /// The button takes its container's width.
    var fill = false
    var height: CGFloat = 44

    func makeBody(configuration: Configuration) -> some View {
        HubFilledButtonBody(configuration: configuration, fill: fill, height: height)
    }
}

private struct HubFilledButtonBody: View {
    let configuration: ButtonStyleConfiguration
    let fill: Bool
    let height: CGFloat
    @Environment(\.isEnabled) private var enabled

    var body: some View {
        configuration.label
            .foregroundStyle(enabled ? Color.white : Color(.tertiaryLabel))
            .padding(.horizontal, 18)
            .frame(maxWidth: fill ? .infinity : nil, minHeight: height)
            .background(enabled ? Color("AccentFill") : Color(.tertiarySystemFill), in: Capsule())
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.75 : 1)
    }
}

/// The copy feedback (R11): the text goes to the clipboard of this device only (no Handoff), and the hub's capsule
/// says «Скопировано», with no haptic.
@MainActor
enum CopyFeedback {
    static func copy(_ text: String, app: AppModel?) {
        UIPasteboard.general.setItems([[UTType.utf8PlainText.identifier: text]], options: [.localOnly: true])
        app?.showToast(L.Tabs.copied, symbol: "doc.on.doc", haptic: nil)
    }
}
