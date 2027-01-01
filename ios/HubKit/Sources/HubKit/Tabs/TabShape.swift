import Foundation

// What a tab and a row's page look like without their words («Screen = one frame», docs/DESIGN.md §4.1). A shape is a
// document of its own: each text is stand-in letters of about the same width, each id a number, and nothing a tap could
// do is left. The app draws it with the views that draw the real one, its texts as still bars, so the bars take the very
// room of what comes after them. It says nothing of its module's data but how long the texts were, and of a code or a key
// not even that: it may outlive the document it was made of.

/// Letters that take the place of a text's own.
enum StandIn {
    /// More of a text than this is below the screen's end.
    private static let limit = 600

    /// The place of a key, a code or what a QR code holds: always the same, whatever its length.
    static let code = "xxxxx xxxxx xxxx"

    /// A letter about as wide as `c` is in the system font.
    static func letter(_ c: Character) -> Character {
        guard let scalar = c.unicodeScalars.first else { return "x" }
        if scalar.properties.isIdeographic { return "\u{4E00}" }
        return (0x400...0x52F).contains(scalar.value) ? "\u{43D}" : "x"
    }

    /// The text's place: its line breaks and its length, in words of five letters whatever its own words were.
    static func words(_ text: String) -> String {
        text.prefix(limit).split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).map { line in
            String(line.enumerated().map { i, c in i % 6 == 5 && i < line.count - 1 ? " " : letter(c) })
        }.joined(separator: "\n")
    }

    /// The same for a meta line, which breaks at its « · ».
    static func parts(_ text: String) -> String {
        text.components(separatedBy: " · ").map(words).joined(separator: " · ")
    }
}

extension TabDocument {
    /// The rows a shape has at most: a screen shows no more.
    static let shapeRows = 12

    /// The tab without its words: what its first screen draws (header buttons, attention card, sections and rows).
    public var shape: TabDocument {
        var room = Self.shapeRows
        var shapes: [TabSection] = []
        for section in sections where room > 0 {
            let shown = section.previewRows ?? section.rows
            let isWhole = shown.count <= room
            let folds = isWhole && section.previewRows != nil
            var rows = shown.prefix(room).enumerated().map { $1.shape(id: "\($0)") }
            room -= rows.count
            // «Show all» stands for the rows it hides: two are enough to have it.
            if folds { rows += (0..<2).map { TabRow(id: "more.\($0)", title: "") } }
            shapes.append(TabSection(id: "\(shapes.count)", title: section.title.map(StandIn.words),
                                     footer: isWhole ? section.phoneFooter.map(StandIn.words) : nil, rows: rows,
                                     preview: folds ? shown.count : 0, search: section.search == nil ? nil : .on))
        }
        let buttons = actions.prefix(Self.maxActions).enumerated().map { i, action in
            TabAction(id: "\(i)", title: StandIn.words(action.title),
                      icon: action.icon.flatMap(TabIcons.sfSymbol) == nil ? nil : "plus", held: true)
        }
        let card = attention.map {
            TabAttention(title: StandIn.words($0.title), subtitle: $0.subtitle.map(StandIn.words), tone: $0.tone,
                         action: TabAction(id: "0", title: StandIn.words($0.action.title), held: true), isPlaceholder: true)
        }
        return TabDocument(sections: isEmpty ? [] : shapes, actions: buttons, attention: card)
    }

    /// A tab nothing is known of: two sections of rows with a tile and a meta line.
    public static let anyShape: TabDocument = {
        func rows(_ lengths: [(Int, Int)]) -> [TabRow] {
            lengths.enumerated().map { i, n in
                TabRow(id: "\(i)", title: String(repeating: "x", count: n.0),
                       subtitle: String(repeating: "x", count: n.1), lead: .symbol("list"))
            }
        }
        return TabDocument(sections: [
            TabSection(id: "0", title: "xxxxx xxxx", rows: rows([(18, 12), (20, 28)])),
            TabSection(id: "1", title: "xxxxx x", rows: rows([(15, 17), (17, 22), (13, 20), (18, 9)])),
        ]).shape
    }()
}

extension TabRow {
    fileprivate func shape(id: String) -> TabRow {
        let hasLead = lead?.drawable != nil
        let hasLink = !page && (url != nil || linkHeld)
        // A row with the «⋯» at its end (the app's rule): its words have less room.
        let showsMore = !page && !hasLink && !actions.isEmpty && !(actions.count == 1 && tap != nil)
        // A status line wraps in full, an ordinary one stops at three lines.
        let isAlarm = [lead?.tone, badge?.tone].contains { $0 == .warning || $0 == .danger }
        let isStatus = isAlarm || lead?.symbol.map(TabIcons.isStatus) == true
        return TabRow(id: id, title: StandIn.words(title), subtitle: subtitle.map(StandIn.parts),
                      detail: detail.map(StandIn.words), emoji: !hasLead && emoji != nil ? "x" : nil,
                      badge: badge.map { TabBadge(text: StandIn.words($0.text), tone: isAlarm ? .warning : .neutral) },
                      actions: showsMore ? [TabAction(id: "0", title: "", held: true)] : [],
                      people: people.prefix(TabLimits.maxPeople).shape,
                      lead: hasLead ? .symbol(isStatus ? "done" : "list") : nil, linkHeld: hasLink)
    }
}

extension Sequence where Element == TabPerson {
    fileprivate var shape: [TabPerson] {
        enumerated().map { TabPerson(id: "\($0)", name: StandIn.words($1.name), initial: "x") }
    }
}

extension TabPage {
    /// The page without its words.
    public var shape: TabPage {
        TabPage(emoji: lead?.drawable == nil && emoji != nil ? "x" : nil, title: StandIn.words(title),
                subtitle: subtitle.map(StandIn.words), badge: badge.map { TabBadge(text: StandIn.words($0.text)) },
                blocks: blocks.prefix(TabLimits.maxBlocks).filter(\.isDrawable).map { block in
                    TabBlock(type: block.type, title: block.title.map(StandIn.words),
                             text: block.text.map { block.kind == .qr ? StandIn.code : StandIn.words($0) },
                             facts: block.facts.map {
                                 TabFact(label: StandIn.words($0.label), value: $0.mono ? StandIn.code : StandIn.words($0.value), mono: $0.mono)
                             },
                             people: block.people.prefix(TabLimits.maxPeople).shape,
                             caption: block.caption == nil ? nil : StandIn.code, steps: block.phoneSteps.map(StandIn.words))
                },
                actions: actions.enumerated().map {
                    TabAction(id: "\($0)", title: StandIn.words($1.title), style: $1.style, held: true)
                },
                edit: edit?.form == nil ? nil : TabAction(id: "0", title: StandIn.words(edit?.title ?? ""), held: true),
                lead: lead?.drawable == nil ? nil : .symbol("list"))
    }

    /// A page of a section none was seen of: a subtitle and one card of three facts.
    public static let anyShape = TabPage(title: "xxxxx xxxxx", subtitle: "xxxxx xxxxx xxxx", blocks: [
        TabBlock(type: "facts", title: "xxxxx xxx", facts: [
            TabFact(label: "xxxxx xxxx", value: "xxxxx xxxxx xxx"), TabFact(label: "xxxxx xxxxx xxxx", value: "xxx"),
            TabFact(label: "xxxxx xxxxx", value: "xxxxx xx"),
        ]),
    ]).shape
}

extension TabPage {
    /// What a refresh may change only while the person is not busy on the page: the blocks (kind, title, facts'
    /// labels, steps), the buttons, «Edit», the tile and whether a subtitle and a badge are there. Equal signatures:
    /// only words changed, applied in place at once.
    public var structure: [String] {
        var parts = ["lead:\(lead == nil ? "" : "l")\(emoji == nil ? "" : "e")", "sub:\(subtitle != nil)",
                     "badge:\(badge != nil)", "edit:\(edit?.id ?? "")"]
        parts += actions.map { "action:\($0.id):\($0.style)" }
        for keyed in TabBlock.keyed(blocks) {
            parts.append("block:\(keyed.id):" + keyed.item.facts.map(\.label).joined(separator: "|")
                         + ":\(keyed.item.steps.count):\(keyed.item.people.count)")
        }
        return parts
    }
}
