import Foundation

/// What a page looks like without its words («Screen = one frame»): the skeleton of a cold page is drawn in this shape,
/// remembered from the last page the person saw in the same section, so the page then replaces it in one frame with
/// nothing moving.
public struct PageShape: Sendable, Hashable {
    public struct Block: Sendable, Hashable {
        /// `TabBlock.type`.
        public var kind: String
        public var titled: Bool
        /// Facts or steps in it; a text, people or QR block is drawn as `lines` lines.
        public var lines: Int

        public init(kind: String, titled: Bool, lines: Int) {
            self.kind = kind
            self.titled = titled
            self.lines = lines
        }
    }

    public var hasSubtitle: Bool
    public var plainButtons: Int
    public var blocks: [Block]
    public var destructive: Int
    /// The title of the page's «Edit» (the toolbar holds it from the first frame), nil without one.
    public var editTitle: String?

    public init(hasSubtitle: Bool, plainButtons: Int, blocks: [Block], destructive: Int, editTitle: String?) {
        self.hasSubtitle = hasSubtitle
        self.plainButtons = plainButtons
        self.blocks = blocks
        self.destructive = destructive
        self.editTitle = editTitle
    }

    /// A page's shape.
    public init(_ page: TabPage) {
        hasSubtitle = page.subtitle != nil
        plainButtons = page.actions.filter { $0.style != .destructive }.count
        destructive = page.actions.count - plainButtons
        blocks = page.blocks.prefix(TabLimits.maxBlocks).filter(\.isDrawable).map { block in
            let lines = switch block.kind {
            case .facts: max(1, block.facts.count)
            case .steps: max(1, block.steps.count)
            case .text: 2
            default: 1
            }
            return Block(kind: block.type, titled: block.title != nil, lines: lines)
        }
        editTitle = page.edit?.form != nil ? page.edit?.title : nil
    }

    /// The shape before any page of the section was seen: a subtitle and one card of three facts.
    public static let unknown = PageShape(hasSubtitle: true, plainButtons: 0,
                                          blocks: [Block(kind: "facts", titled: true, lines: 3)], destructive: 0,
                                          editTitle: nil)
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
