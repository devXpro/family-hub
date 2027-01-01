import HubKit
import SwiftUI

// The page blocks of the UI-0 interface (§1.5, §1.6): the QR element, numbered steps and a fact in mono. The app is a
// phone, so each takes its phone layout.

/// The QR element on a phone: the code first (the caption, else the text, in mono, selectable), then «Скопировать» and
/// «Показать QR-код» side by side at the element's width while both labels fit (words only), else stacked, each full
/// width. «Показать QR-код» shows the QR in place above the code and goes away. «Скопировать» copies `text`, the value
/// a scan gives, so a paste equals a scan.
struct QRBlockView: View {
    let text: String
    let caption: String?
    @State private var shown = false
    @Environment(AppModel.self) private var app: AppModel?

    var body: some View {
        VStack(spacing: 16) {
            if shown {
                QRPlate(text: text, side: 200)
                    .transition(.opacity)
            }
            Text(verbatim: caption ?? text)
                .font(.title3.monospaced().weight(.semibold))
                .multilineTextAlignment(.center)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("qr.code")
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    copyButton
                    if !shown { showButton }
                }
                .fixedSize()
                VStack(spacing: 10) {
                    copyButton.frame(maxWidth: .infinity)
                    if !shown { showButton.frame(maxWidth: .infinity) }
                }
            }
        }
        .frame(maxWidth: .infinity)
        .calmAnimation(value: shown)
    }

    private var copyButton: some View {
        Button { CopyFeedback.copy(text, app: app) } label: {
            Text(L.Tabs.qrCopy).font(.subheadline.weight(.semibold))
        }
        .buttonStyle(HubTintedButtonStyle(fill: true))
        .accessibilityIdentifier("qr.copy")
    }

    private var showButton: some View {
        Button { shown = true } label: {
            Text(L.Tabs.qrShow).font(.subheadline.weight(.semibold))
        }
        .buttonStyle(HubTintedButtonStyle(fill: true))
        .accessibilityIdentifier("qr.show")
    }
}

/// A QR code drawn on the device: black on a white plate in both appearances, error correction M, a quiet zone of at
/// least four modules.
struct QRPlate: View {
    let text: String
    let side: CGFloat

    var body: some View {
        let code = QRCode.image(for: text, scale: 1)
        // The modules across, the generator's own margin included: four of them make the quiet zone.
        let modules = max(code?.size.width ?? 25, 1)
        let quiet = 4 * side / modules
        Group {
            if let image = QRCode.image(for: text) {
                Image(uiImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
            } else {
                Color.clear
            }
        }
        .frame(width: side, height: side)
        .padding(quiet)
        .background(Color.white, in: .rect(cornerRadius: 12, style: .continuous))
        .accessibilityElement()
        .accessibilityLabel(Text(L.Tabs.qrLabel))
        .accessibilityAddTraits(.isImage)
        .accessibilityIdentifier("qr.image")
    }
}

/// Numbered steps in the hub's StepList layout: a 22 pt number circle (the accent tint) and a hanging indent.
struct StepListView: View {
    let steps: [String]
    @ScaledMetric(relativeTo: .body) private var circle: CGFloat = 22

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ForEach(StableKeys.keyed(steps) { $0 }) { keyed in
                let index = keyed.index
                let step = keyed.item
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(verbatim: "\(index + 1)")
                        .font(.footnote.weight(.semibold).monospacedDigit())
                        .foregroundStyle(Color.accentTinted)
                        .frame(width: circle, height: circle)
                        .background(Color.accentTint, in: .circle)
                        .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 5 }
                        .accessibilityHidden(true)
                    Text(verbatim: step)
                        .font(.body)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A fact whose value is in mono (keys, codes): on a phone under its label, at the label's leading edge, selectable,
/// wrapping and never cut.
struct MonoFactView: View {
    let fact: TabFact

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(verbatim: fact.label)
                .foregroundStyle(Color(.label))
            Text(verbatim: fact.value)
                .font(.body.monospaced())
                .foregroundStyle(Color.label2)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
