import HubKit
import SwiftUI

// The small parts the Управление screens share (IA §1.1). The module tile is `ModuleTileView` of `UI/Services/`.

// MARK: Tiles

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
struct AdminStatusCapsule: View {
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
