import HubKit
import SwiftUI
import UIKit

// People on a row, on a page and in a form (the tab redesign's SPEC §1, the polish's §1.6): a circle in the person's
// colour with the white initial, then the name. The colour is the one the hub gives each person by the family's order
// (`TabPerson.color`), else it follows the person's id (`PeoplePalette`), so everyone has one colour everywhere, in the
// app and in the web. In dark mode the circle is the palette's muted `darkSolid`.

extension PeoplePalette.Entry {
    /// The entry's colour: its light hex in the light appearance, its dark hex in the dark one.
    var color: Color {
        Color(UIColor { traits in
            let hex = traits.userInterfaceStyle == .dark ? dark : light
            return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                           blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        })
    }
}

/// What a chip needs of a person: shared by a row's people, a page's and a form's options.
struct PersonDisplay: Identifiable, Equatable {
    let id: String
    let name: String
    let initial: String
    /// The palette index of the person's colour.
    let colorIndex: Int

    init(_ person: TabPerson) {
        id = person.id
        name = person.name
        initial = person.displayInitial
        colorIndex = person.colorIndex
    }

    init(_ option: FormOption) {
        id = option.id
        name = option.label
        initial = option.displayInitial
        colorIndex = PeoplePalette.index(color: option.color, id: option.id)
    }
}

/// The circle: the person's colour, the initial in white. `ring` outlines it in the card's colour, so that overlapped
/// circles stay apart.
struct PersonCircle: View {
    let person: PersonDisplay
    var size: CGFloat = 20
    var ring: Color?
    var dimmed = false
    @ScaledMetric(relativeTo: .footnote) private var scale: CGFloat = 1
    @Environment(\.drawsBars) private var drawsBars

    private var fill: Color {
        drawsBars ? Color(.systemFill) : PeoplePalette.entries[person.colorIndex].solidColor.opacity(dimmed ? 0.45 : 1)
    }

    var body: some View {
        let side = size * scale.tileFactor
        Text(verbatim: drawsBars ? "" : person.initial)
            .font(.system(size: side * 0.55, weight: .bold))
            .foregroundStyle(.white)
            .frame(width: side, height: side)
            .background(fill, in: .circle)
            .overlay { if let ring { Circle().stroke(ring, lineWidth: 2) } }
            .accessibilityHidden(true)
    }
}

/// A row's people at the end of its meta line: one or two named chips; three and more, the circles overlapped with
/// the count and a localized "people" word.
struct PeopleChips: View {
    let people: [TabPerson]
    @Environment(\.colorScheme) private var scheme

    private var chipFill: Color { Color(.tertiarySystemGroupedBackground) }
    private var card: Color { Color(.secondarySystemGroupedBackground) }

    var body: some View {
        if people.count <= 2 {
            HStack(spacing: 6) {
                ForEach(people) { person in
                    HStack(spacing: 5) {
                        PersonCircle(person: PersonDisplay(person))
                        Text(verbatim: person.name)
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(Color(.label))
                            .lineLimit(1)
                    }
                    .padding(.vertical, 2)
                    .padding(.leading, 2)
                    .padding(.trailing, 8)
                    .background(chipFill, in: .capsule)
                }
            }
        } else {
            HStack(spacing: 5) {
                HStack(spacing: -5) {
                    ForEach(people.prefix(3)) { person in
                        PersonCircle(person: PersonDisplay(person), ring: chipFill)
                    }
                }
                Text(verbatim: "\(people.count) \(String(localized: L.Tabs.peopleWord))")
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(Color(.label))
                    .lineLimit(1)
            }
            .padding(.vertical, 2)
            .padding(.leading, 2)
            .padding(.trailing, 8)
            .background(chipFill, in: .capsule)
        }
    }
}

/// The larger chips of a page's people card: a 28 pt circle and the name at 15 pt.
struct LargePersonChip: View {
    let person: TabPerson

    var body: some View {
        HStack(spacing: 8) {
            PersonCircle(person: PersonDisplay(person), size: 28)
            Text(verbatim: person.name)
                .font(.subheadline.weight(.medium))
                .nameText()
        }
        .padding(4)
        .padding(.trailing, 8)
        .background(Color(.tertiarySystemGroupedBackground), in: .capsule)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: person.name))
    }
}

/// Lays its subviews out in lines, wrapping as a paragraph does (the people of a page, the options of a form).
struct FlowLayout: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        return arrange(width: width, subviews: subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let placed = arrange(width: bounds.width, subviews: subviews)
        for (subview, frame) in zip(subviews, placed.frames) {
            subview.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                          proposal: ProposedViewSize(width: frame.width, height: frame.height))
        }
    }

    private func arrange(width: CGFloat, subviews: Subviews) -> (size: CGSize, frames: [CGRect]) {
        var frames: [CGRect] = []
        var x: CGFloat = 0
        var y: CGFloat = 0
        var lineHeight: CGFloat = 0
        var widest: CGFloat = 0
        for subview in subviews {
            var size = subview.sizeThatFits(.unspecified)
            if size.width > width { size = subview.sizeThatFits(ProposedViewSize(width: width, height: nil)) }
            if x > 0, x + size.width > width {
                x = 0
                y += lineHeight + spacing
                lineHeight = 0
            }
            frames.append(CGRect(origin: CGPoint(x: x, y: y), size: size))
            x += size.width + spacing
            lineHeight = max(lineHeight, size.height)
            widest = max(widest, x - spacing)
        }
        return (CGSize(width: widest, height: y + lineHeight), frames)
    }
}
