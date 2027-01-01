import HubKit
import SwiftUI

// The pieces of the «Ресурсы» page, concept A «Хранилище» (iPhone Settings → Storage): the thick stacked bar, its
// legend, a container against its own limit, a module that opens in place, and the level's words.

/// A part's swatch: a solid colour, stripes of several, or the hatch.
struct ResSwatch: View {
    let fill: BarPart.Fill
    var ring = false
    var size: CGFloat = 12

    var body: some View {
        ResFillView(fill: fill)
            .frame(width: size, height: size)
            .clipShape(.rect(cornerRadius: 3, style: .continuous))
            .overlay {
                if ring { RoundedRectangle(cornerRadius: 3, style: .continuous).strokeBorder(ResPalette.other, lineWidth: 1) }
            }
            .accessibilityHidden(true)
    }
}

/// What a part is filled with.
struct ResFillView: View {
    let fill: BarPart.Fill

    var body: some View {
        switch fill {
        case .solid(let color):
            Rectangle().fill(color)
        case .stripes(let colors):
            HStack(spacing: 0) {
                ForEach(Array(colors.enumerated()), id: \.offset) { _, color in Rectangle().fill(color) }
            }
        case .hatched:
            ZStack {
                Rectangle().fill(ResPalette.free)
                Hatch().stroke(ResPalette.other, lineWidth: 2)
            }
            .clipped()
        }
    }
}

/// Diagonal lines 6 pt apart (the system's reserve).
private struct Hatch: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        var x = -rect.height
        while x < rect.width {
            p.move(to: CGPoint(x: x, y: rect.maxY))
            p.addLine(to: CGPoint(x: x + rect.height, y: rect.minY))
            x += 6
        }
        return p
    }
}

/// The thick stacked bar: 2 pt gaps, rounded parts; a part under 0.6 % draws nothing. One VoiceOver element that
/// reads every part with its amount.
struct ResBar: View {
    let label: String
    let parts: [BarPart]
    let shown: (Double) -> String
    var height: CGFloat = 28
    var radius: CGFloat = 4

    var body: some View {
        let drawn = ResBars.drawn(parts)
        let total = drawn.reduce(0) { $0 + $1.value }
        GeometryReader { geo in
            let room = max(0, geo.size.width - CGFloat(max(0, drawn.count - 1)) * 2)
            HStack(spacing: 2) {
                ForEach(drawn) { part in
                    ResFillView(fill: part.fill)
                        .frame(width: total > 0 ? room * part.value / total : 0)
                        .clipShape(.rect(cornerRadius: radius, style: .continuous))
                }
            }
        }
        .frame(height: height)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: label))
        .accessibilityValue(Text(verbatim: parts.map { "\($0.name) \(shown($0.value))" }.joined(separator: ", ")))
    }
}

/// The legend: a swatch and a name each, wrapping; the numbers live in the lines and the lists.
struct ResLegend: View {
    let parts: [BarPart]

    var body: some View {
        FlowLayout(spacing: 12) {
            ForEach(parts) { part in
                HStack(spacing: 6) {
                    ResSwatch(fill: part.fill, ring: part.isFree)
                    Text(verbatim: part.name).font(.subheadline)
                }
            }
        }
        .accessibilityHidden(true)
    }
}

/// One resource of the server: its heading with what is free, the big number with «из …», and the bar.
struct ResMeter: View {
    let title: LocalizedStringResource
    let big: String
    let of: String
    let free: String
    let parts: [BarPart]
    let shown: (Double) -> String

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(title).font(.headline)
                Spacer(minLength: 8)
                Text(verbatim: free).font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
            }
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: big).font(.system(size: 34, weight: .bold)).monospacedDigit()
                    .minimumScaleFactor(0.6).lineLimit(1)
                Text(verbatim: of).font(.callout).foregroundStyle(.secondary)
            }
            ResBar(label: String(localized: title), parts: parts, shown: shown)
                .padding(.top, 4)
        }
    }
}

/// The level's words with the warning glyph: «близко к лимиту», «у лимита».
struct ResLevelWords: View {
    let level: ResLevel

    var body: some View {
        if let words = level.words {
            Label { Text(words) } icon: { Image(systemName: "exclamationmark.triangle") }
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(level.text)
                .labelStyle(.titleAndIcon)
        }
    }
}

/// A small line of a container's last hour (memory), drawn only where it changes.
struct ResSparkline: View {
    let values: [Int]
    let color: Color

    var body: some View {
        GeometryReader { geo in
            let top = Double(values.max() ?? 1)
            Path { p in
                for (i, v) in values.enumerated() {
                    let x = geo.size.width * CGFloat(i) / CGFloat(max(1, values.count - 1))
                    let y = geo.size.height * (1 - CGFloat(Double(v) / max(top, 1)))
                    if i == 0 { p.move(to: CGPoint(x: x, y: y)) } else { p.addLine(to: CGPoint(x: x, y: y)) }
                }
            }
            .stroke(color, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))
        }
        .frame(height: 22)
        .accessibilityHidden(true)
    }
}

/// One container: its label, the technical name, memory against its own limit, CPU and uptime, the level's words, the
/// peak of the hour, the builder's cache.
struct ResContainerRow: View {
    let container: ResourceContainer
    /// A line that was there once (the chart, the level's words, the peak) keeps its place: only its words change.
    let keeper: RowKeeper
    var now: Date = .now

    var body: some View {
        let level = ResLevel(share: container.limitShare)
        HStack(alignment: .top, spacing: 12) {
            lead.padding(.top, 2)
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(verbatim: container.label)
                    Spacer(minLength: 8)
                    Text(verbatim: ResFormat.mem(container.mem)).fontWeight(.semibold).monospacedDigit()
                }
                Text(verbatim: container.name)
                    .font(.footnote.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .environment(\.layoutDirection, .leftToRight)
                if let share = container.limitShare {
                    meter(share: share, level: level)
                }
                if keeper.once("line.\(container.name)", container.sparkline != nil), let line = container.history?.mem, line.count > 1 {
                    ResSparkline(values: line, color: level.fill)
                }
                FlowLayout(spacing: 4) {
                    Text(verbatim: limitWords + "  ").foregroundStyle(level == .ok ? Color.secondary : level.text)
                        .fontWeight(level == .ok ? .regular : .semibold)
                    Text(verbatim: cpuWords).foregroundStyle(.secondary)
                }
                .font(.footnote)
                .monospacedDigit()
                if keeper.keepsLevel(of: container) {
                    // Back to normal: the words go, their line stays.
                    ResLevelWords(level: level == .ok ? .near : level)
                        .opacity(level == .ok ? 0 : 1)
                        .accessibilityHidden(level == .ok)
                }
                if let peak = keeper.peak(of: container) {
                    Text(L.Res.peak(ResFormat.mem(peak))).font(.footnote).foregroundStyle(.secondary).monospacedDigit()
                }
                if container.role == .builder, keeper.once("cache.\(container.name)", container.memCache > 0) {
                    Text(L.Res.cache(ResFormat.mem(container.memCache))).font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var lead: some View {
        if container.role == .worker, let person = container.person {
            AvatarView(id: container.worker ?? container.name, name: person.name, colorIndex: person.color)
        } else {
            IconTile(symbol: container.symbol, color: Color(tile: .gray))
        }
    }

    private func meter(share: Double, level: ResLevel) -> some View {
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(ResPalette.free)
                Capsule().fill(level.fill).frame(width: max(6, geo.size.width * min(1, share)))
            }
        }
        .frame(height: 8)
        .padding(.top, 4)
        .accessibilityHidden(true)
    }

    private var limitWords: String {
        guard let share = container.limitShare else { return String(localized: L.Res.noLimit) }
        return String(localized: L.Res.shareOf(ResFormat.share(share), ResFormat.mem(container.memLimit)))
    }

    private var cpuWords: String {
        var parts = [String(localized: L.Res.cpuShort(ResFormat.cpu(container.cpu)))]
        if let started = container.startedAt {
            parts.append(String(localized: L.Res.uptime(ResFormat.uptime(since: started, now: now))))
        }
        return parts.joined(separator: " · ")
    }
}

/// A module that opens in place into its containers: the tile, the name, the level's words or the number of
/// containers, a bar of its share in its colour, its memory and CPU, the chevron.
struct ResModuleRow: View {
    let group: ResourceGroup
    let name: String
    let color: Color
    /// Its memory against the biggest module's.
    let share: Double
    let open: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 12) {
                ModuleTileView(id: group.moduleID, size: .list)
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: name).foregroundStyle(Color.primary).lineLimit(1)
                    let level = ResLevel.worst(group.containers)
                    if level == .ok {
                        Text(L.Res.containers(group.containers.count)).font(.subheadline).foregroundStyle(.secondary)
                    } else {
                        ResLevelWords(level: level)
                    }
                    GeometryReader { geo in
                        Capsule().fill(color).frame(width: max(6, geo.size.width * min(1, share)))
                    }
                    .frame(height: 6)
                    .padding(.top, 3)
                    .accessibilityHidden(true)
                }
                VStack(alignment: .trailing, spacing: 3) {
                    Text(verbatim: ResFormat.mem(group.mem)).fontWeight(.semibold).foregroundStyle(Color.primary)
                    Text(L.Res.cpuShort(ResFormat.cpu(group.cpu))).font(.subheadline).foregroundStyle(.secondary)
                }
                .monospacedDigit()
                Image(systemName: "chevron.down")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.secondary.opacity(0.6))
                    .rotationEffect(.degrees(open ? 180 : 0))
                    .accessibilityHidden(true)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("res.module.\(group.moduleID)")
    }
}
