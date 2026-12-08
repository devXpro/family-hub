import CoreImage.CIFilterBuiltins
import HubKit
import SwiftUI
import UIKit
import UniformTypeIdentifiers

// The small parts of the Family tab's screens: tiles, avatars, the one-time link (QR, copy, share), formats.

// MARK: Formats

/// Dates and times in the app's language, as the web's `fmtDate`, `fmtRelative` and `fmtDuration` write them.
enum FamilyFormat {
    /// «через 20 ч», «2 мин назад».
    static func relative(_ date: Date, now: Date = .now) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .short
        return formatter.localizedString(for: date, relativeTo: now)
    }

    static func day(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .omitted) }

    static func dateTime(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .shortened) }

    static func time(_ date: Date) -> String { date.formatted(date: .omitted, time: .shortened) }

    /// «23 ч 59 мин»: the time left, at most two units.
    static func duration(_ seconds: TimeInterval) -> String {
        Duration.seconds(max(60, Int(seconds.rounded(.up)))).formatted(
            .units(allowed: [.days, .hours, .minutes], width: .abbreviated, maximumUnitCount: 2))
    }

    /// A joined subtitle: the parts that exist, with the web's middle dot.
    static func join(_ parts: [String?]) -> String {
        parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

// MARK: Tiles

extension Color {
    /// A tile colour of the web's palette (the same in light and dark).
    init(tile: TileColor) {
        let rgb = tile.lightRGB
        self.init(red: Double((rgb >> 16) & 0xFF) / 255, green: Double((rgb >> 8) & 0xFF) / 255,
                  blue: Double(rgb & 0xFF) / 255)
    }
}

/// An SF Symbol on a coloured rounded square, the iOS Settings way (IA `IconTile`).
struct IconTile: View {
    let symbol: String
    var color: Color = Color(tile: .gray)
    var size: CGFloat = 30

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.52, weight: .semibold))
            .foregroundStyle(Color.white)
            .frame(width: size, height: size)
            .background(color.gradient, in: .rect(cornerRadius: size * 0.23, style: .continuous))
            .accessibilityHidden(true)
    }
}

/// A person's initials on a tile colour picked from their id, as the web's `Avatar` does.
struct AvatarView: View {
    let id: String
    let name: String
    var size: CGFloat = 30

    var body: some View {
        Text(verbatim: Self.initials(name))
            .font(.system(size: size * 0.4, weight: .semibold))
            .foregroundStyle(Color.white)
            .frame(width: size, height: size)
            .background(Circle().fill(Color(tile: TilePalette.color(for: id)).gradient))
            .accessibilityHidden(true)
    }

    /// The first letters of the first two words, in capitals; «?» for no name.
    static func initials(_ name: String) -> String {
        let letters = name.split(whereSeparator: \.isWhitespace).prefix(2).compactMap { $0.first.map { String($0).uppercased() } }
        return letters.isEmpty ? "?" : letters.joined()
    }
}

/// A row of a list with a settings tile: title, the value on the right (a count, a name).
struct TileRow: View {
    let symbol: String
    var color: Color = Color(tile: .gray)
    let title: LocalizedStringResource
    var value: String?
    var titleColor: Color = .primary

    var body: some View {
        HStack(spacing: 12) {
            IconTile(symbol: symbol, color: color)
            Text(title).foregroundStyle(titleColor)
            Spacer(minLength: 8)
            if let value {
                Text(verbatim: value).foregroundStyle(.secondary).monospacedDigit()
            }
        }
        .contentShape(.rect)
    }
}

/// A placeholder row of a list that loads (G1): nothing for 150 ms, then redacted rows.
struct DelayedPlaceholderRows: View {
    var count = 3
    @State private var shows = false

    var body: some View {
        Group {
            if shows {
                ForEach(0..<count, id: \.self) { _ in
                    Label { Text(verbatim: "Placeholder row text") } icon: { Image(systemName: "square.fill") }
                        .redacted(reason: .placeholder)
                }
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(150))
            shows = true
        }
    }
}

/// A short error in a list (`ErrorState`, compact) with «Повторить».
struct CompactError: View {
    let error: any Error
    let retry: () -> Void

    var body: some View {
        VStack(spacing: 10) {
            Label { Text(verbatim: ErrorWords.text(for: error)) } icon: {
                Image(systemName: "exclamationmark.triangle").foregroundStyle(.orange)
            }
            .font(.subheadline)
            .multilineTextAlignment(.leading)
            Button(action: retry) { Text(L.retry) }
                .buttonStyle(.glass)
        }
        .frame(maxWidth: .infinity)
    }
}

// MARK: The one-time link

/// A QR code (Core Image), black on white whatever the appearance, so every camera reads it.
struct QRCodeView: View {
    let text: String
    var size: CGFloat = 200
    var label: LocalizedStringResource

    var body: some View {
        Group {
            if let image = QRCode.image(for: text) {
                Image(uiImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: size, height: size)
            } else {
                Color.clear.frame(width: size, height: size)
            }
        }
        .padding(12)
        .background(Color.white, in: .rect(cornerRadius: 16, style: .continuous))
        .accessibilityElement()
        .accessibilityLabel(Text(label))
        .accessibilityAddTraits(.isImage)
    }
}

enum QRCode {
    /// The code's picture, scaled up in whole pixels; nil for text that does not fit.
    static func image(for text: String, scale: CGFloat = 10) -> UIImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage?.transformed(by: CGAffineTransform(scaleX: scale, y: scale)),
              let cgImage = CIContext().createCGImage(output, from: output.extent) else { return nil }
        return UIImage(cgImage: cgImage)
    }
}

/// A one-time link made right now (an invite, a device link, a recovery link, IA `InviteLink`/`TimedLink`): the QR
/// code, the time left, the link to copy, the share sheet and the footnote. When it has expired the QR code dims and
/// only the footnote stays; the caller offers a new one. The link is shown once and never kept.
struct OneTimeLinkView: View {
    let url: String
    let expiresAt: Date
    /// The clock, so a screen that also reacts to the expiry (a «Создать новую» button) ticks once for both.
    let now: Date
    let shareText: String
    let footnote: String
    let qrLabel: LocalizedStringResource
    /// The time-left line; nil shows the expiry date instead (an invite lasts longer than a day's countdown suits).
    var showsCountdown = true

    @State private var copied = false

    private var expired: Bool { expiresAt <= now }

    var body: some View {
        VStack(spacing: 14) {
            QRCodeView(text: url, label: qrLabel)
                .opacity(expired ? 0.2 : 1)
                .animation(.smooth, value: expired)
            Group {
                if expired {
                    Text(L.Family.linkExpired).foregroundStyle(.red)
                } else if showsCountdown {
                    Text(L.Family.linkLeft(FamilyFormat.duration(expiresAt.timeIntervalSince(now))))
                        .foregroundStyle(.secondary)
                }
            }
            .font(.subheadline.monospacedDigit())
            if !expired {
                copyRow
                ShareLink(item: url, message: Text(verbatim: shareText)) {
                    Label { Text(L.Family.share) } icon: { Image(systemName: "square.and.arrow.up") }
                        .frame(maxWidth: .infinity, minHeight: 30)
                }
                .buttonStyle(.glass)
                .controlSize(.large)
            }
            Text(verbatim: footnote)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    /// The link in monospace, wrapping after each `/`, with a copy button: the copy never leaves the device and goes
    /// when the link stops working.
    private var copyRow: some View {
        Button {
            UIPasteboard.general.setItems([[UTType.plainText.identifier: url]],
                                          options: [.localOnly: true, .expirationDate: expiresAt])
            copied = true
            Task {
                try? await Task.sleep(for: .seconds(2))
                copied = false
            }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Text(verbatim: url.replacingOccurrences(of: "/", with: "/\u{200B}"))
                    .font(.footnote.monospaced())
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.leading)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
                    .foregroundStyle(copied ? Color.green : Color.accentColor)
                    .contentTransition(.symbolEffect(.replace))
            }
            .padding(12)
            .background(Color(.secondarySystemFill), in: .rect(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
        .sensoryFeedback(.impact(weight: .light), trigger: copied) { _, new in new }
        .accessibilityLabel(Text(L.Family.copyLink))
        .accessibilityValue(Text(copied ? L.copied : L.Family.copyLink))
    }
}

// MARK: Pending recovery

/// The read-only banner of a recovery link someone made for the signed-in person (`Me.pendingRecovery`): the person
/// may not have asked for it, so they see who made it and are told whom to ask. They cannot withdraw it.
struct PendingRecoveryBanner: View {
    let pending: PendingRecovery

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
                .accessibilityHidden(true)
            Text(L.Family.pendingRecovery(pending.createdBy.name, FamilyFormat.dateTime(pending.expiresAt)))
                .font(.subheadline)
        }
        .accessibilityElement(children: .combine)
    }
}

extension ActiveHub {
    /// The person's pending recovery link, while it still works.
    var livePendingRecovery: PendingRecovery? {
        guard let pending = me?.pendingRecovery, pending.expiresAt > .now else { return nil }
        return pending
    }
}
