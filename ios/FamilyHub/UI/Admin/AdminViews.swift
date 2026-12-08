import CoreImage.CIFilterBuiltins
import HubKit
import SwiftUI

// The small parts the Управление screens share (IA §1.1). The module tile is a stand-in for the one package A2 builds
// in `UI/Services/`: the coordinator swaps it at merge.

// MARK: Tiles

/// An SF Symbol on a coloured rounded square, the iOS Settings way (IA `IconTile`).
struct IconTile: View {
    let symbol: String
    var color: Color
    var size: CGFloat = 30

    init(_ symbol: String, color: Color, size: CGFloat = 30) {
        self.symbol = symbol
        self.color = color
        self.size = size
    }

    init(_ symbol: String, tile: TileColor, size: CGFloat = 30) {
        self.init(symbol, color: tile.color, size: size)
    }

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.5, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(color.gradient, in: .rect(cornerRadius: size * 0.225, style: .continuous))
            .accessibilityHidden(true)
    }
}

/// A module's tile: its own icon rounded with a hairline edge, or blocks on the colour hashed from its id (IA
/// `ModuleTile`; sizes 30, 44 and 64 pt).
struct AdminModuleTile: View {
    @Environment(AdminStore.self) private var store
    let id: String
    var size: CGFloat = 44

    var body: some View {
        Group {
            if let image = store.icons[id] {
                Image(uiImage: image)
                    .resizable()
                    .scaledToFill()
                    .frame(width: size, height: size)
                    .clipShape(.rect(cornerRadius: size * 0.225, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: size * 0.225, style: .continuous)
                            .strokeBorder(Color.primary.opacity(0.12), lineWidth: 0.5)
                    }
            } else {
                IconTile("square.grid.2x2.fill", tile: TilePalette.color(for: id), size: size)
            }
        }
        .accessibilityHidden(true)
    }
}

/// A person's or a family's initials on its hashed colour.
struct InitialsTile: View {
    let id: String
    let name: String
    var size: CGFloat = 30

    var body: some View {
        Text(verbatim: name.split(separator: " ").prefix(2).compactMap(\.first).map(String.init).joined())
            .font(.system(size: size * 0.4, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(TilePalette.color(for: id).color.gradient, in: .circle)
            .accessibilityHidden(true)
    }
}

// MARK: Rows

/// A dot and its words under a row's title (the web's `StatusDot`; the dot is hidden from VoiceOver).
struct DotSubtitle: View {
    let color: Color
    let text: String

    var body: some View {
        HStack(spacing: 6) {
            Circle().fill(color).frame(width: 8, height: 8).accessibilityHidden(true)
            Text(verbatim: text).lineLimit(2)
        }
    }
}

/// A pill with a state's words in its colour (the web's `StatusPill`).
struct StatusCapsule: View {
    let words: LocalizedStringResource
    let color: Color

    var body: some View {
        Text(words)
            .font(.footnote.weight(.semibold))
            .foregroundStyle(color)
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .background(color.opacity(0.15), in: .capsule)
    }
}

/// Redacted placeholder rows, shown only after 150 ms of loading (G1).
struct PlaceholderRows: View {
    var count = 2
    @State private var shows = false

    var body: some View {
        Group {
            if shows {
                ForEach(0..<count, id: \.self) { _ in
                    Label { Text(verbatim: "Placeholder row title") } icon: { Image(systemName: "square.fill") }
                }
                .redacted(reason: .placeholder)
            } else {
                Color.clear.frame(height: 44)
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(150))
            shows = true
        }
        .accessibilityHidden(true)
    }
}

/// A section's own error, small, with «Повторить» (the web's compact `ErrorState`).
struct CompactError: View {
    let error: any Error
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(ErrorWords.text(for: error)).foregroundStyle(Color.secondary)
            Button(action: retry) { Text(L.retry) }.buttonStyle(.glass)
        }
        .padding(.vertical, 4)
    }
}

/// The words of a footer or intro with `code` spans in monospace (the web's `Rich`).
func richText(_ string: String, base: Font = .footnote) -> Text {
    var result = AttributedString()
    for (i, part) in string.split(separator: "`", omittingEmptySubsequences: false).enumerated() {
        var piece = AttributedString(String(part))
        if i % 2 == 1 { piece.font = base.monospaced() }
        result.append(piece)
    }
    return Text(result)
}

// MARK: Buttons

/// A filled destructive button at the bottom of a sheet.
struct DestructiveFilledButton: View {
    let title: LocalizedStringResource
    var busy = false
    var disabled = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                if busy { ProgressView() }
                Text(title)
            }
            .font(.headline)
            .frame(maxWidth: .infinity, minHeight: 30)
            .foregroundStyle(.white)
        }
        .buttonStyle(.glassProminent)
        .tint(.red)
        .controlSize(.large)
        .disabled(busy || disabled)
    }
}

/// The bottom bar of a sheet or page: the buttons over the content, on the glass of the safe area.
struct BottomBar<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        VStack(spacing: 8) {
            content
        }
        .padding(.horizontal, 20)
        .padding(.top, 8)
        .padding(.bottom, 8)
        .frame(maxWidth: .infinity)
        .background(.regularMaterial)
    }
}

// MARK: Sheets

/// A sheet's frame: its own navigation stack, an inline title and «Отмена».
struct SheetFrame<Content: View>: View {
    @Environment(\.dismiss) private var dismiss
    let title: Text
    var cancel = true
    /// A sheet that only shows something closes with «Готово» instead of «Отмена».
    var done = false
    @ViewBuilder let content: Content

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    if cancel, done {
                        ToolbarItem(placement: .confirmationAction) {
                            Button(role: .confirm) { dismiss() } label: { Text(L.Admin.done) }
                        }
                    } else if cancel {
                        ToolbarItem(placement: .cancellationAction) {
                            Button(role: .cancel) { dismiss() } label: { Text(L.cancel) }
                        }
                    }
                }
        }
    }
}

// MARK: Links (the web's InviteLink and TimedLink)

/// The QR code of a link, black on white whatever the appearance, so a camera reads it.
struct QRCodeView: View {
    let text: String
    var label: LocalizedStringResource
    var side: CGFloat = 200

    var body: some View {
        Group {
            if let image = Self.image(for: text) {
                Image(uiImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
            } else {
                Color.clear
            }
        }
        .frame(width: side, height: side)
        .padding(12)
        .background(Color.white, in: .rect(cornerRadius: 16, style: .continuous))
        .accessibilityElement()
        .accessibilityLabel(Text(label))
    }

    static func image(for text: String) -> UIImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        guard let cg = CIContext().createCGImage(scaled, from: scaled.extent) else { return nil }
        return UIImage(cgImage: cg)
    }
}

/// A link made once for someone: the QR code, the time left, the link to copy, share, and a footnote. Never an
/// «Открыть в приложении» (a link that signs someone in is shown or shared, never handed to another app).
struct LinkCard: View {
    @Environment(AppModel.self) private var model
    let url: String
    let expiresAt: Date
    let shareText: String
    let qrLabel: LocalizedStringResource
    let linkLabel: LocalizedStringResource
    let footnote: LocalizedStringResource
    /// A one-time link counts its time down; an invite shows its expiry in the footnote.
    var countsDown = true

    var body: some View {
        VStack(spacing: 14) {
            TimelineView(.periodic(from: .now, by: 10)) { context in
                let left = expiresAt.timeIntervalSince(context.date)
                let expired = countsDown && left <= 0
                VStack(spacing: 10) {
                    QRCodeView(text: url, label: qrLabel).opacity(expired ? 0.15 : 1)
                    if countsDown {
                        Text(expired ? L.Admin.linkExpired : L.Admin.linkLeft(Self.duration(left)))
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(expired ? Color.red : Color.secondary)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                Text(linkLabel).font(.footnote).foregroundStyle(Color.secondary)
                Text(verbatim: Self.breakable(url))
                    .font(.footnote.monospaced())
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
                    .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 12, style: .continuous))
                    .contextMenu {
                        Button { copy() } label: { Label { Text(L.copy) } icon: { Image(systemName: "doc.on.doc") } }
                    }
            }
            HStack(spacing: 10) {
                Button { copy() } label: {
                    Label { Text(L.copy) } icon: { Image(systemName: "doc.on.doc") }
                        .frame(maxWidth: .infinity)
                }
                if let link = URL(string: url) {
                    ShareLink(item: link, message: Text(shareText)) {
                        Label { Text(L.Admin.inviteShare) } icon: { Image(systemName: "square.and.arrow.up") }
                            .frame(maxWidth: .infinity)
                    }
                }
            }
            .buttonStyle(.glass)
            .controlSize(.large)
            Text(footnote)
                .font(.footnote)
                .foregroundStyle(Color.secondary)
                .multilineTextAlignment(.center)
        }
    }

    private func copy() {
        UIPasteboard.general.setItems([[UIPasteboard.typeAutomatic: url]],
                                      options: [.expirationDate: Date().addingTimeInterval(120), .localOnly: true])
        model.showToast(L.copied, symbol: "doc.on.doc")
    }

    /// The link broken after each `/` so a long address wraps tidily.
    static func breakable(_ url: String) -> String {
        url.replacingOccurrences(of: "/", with: "/\u{200B}")
    }

    /// "23 hr 59 min", rounded up so a link that still works never reads "0 min".
    static func duration(_ seconds: TimeInterval) -> String {
        let minutes = max(1, Int((seconds / 60).rounded(.up)))
        return Duration.seconds(minutes * 60).formatted(.units(allowed: [.hours, .minutes], width: .abbreviated))
    }
}

// MARK: Dates

enum Words {
    /// "in 20 hours", "2 minutes ago".
    static func relative(_ date: Date) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter.localizedString(for: date, relativeTo: .now)
    }

    static func date(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .omitted) }

    static func dateTime(_ date: Date) -> String { date.formatted(date: .abbreviated, time: .shortened) }
}
