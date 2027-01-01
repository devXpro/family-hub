import HubKit
import Observation
import SwiftUI
import UIKit

// A module's tile (IA §1.1 `ModuleTile`, the web's `components/ui/tile.tsx`), for every screen that shows a module:
// its own icon.png, rounded to the tile's radius with a hairline edge; blocks on the module's colour
// (`TilePalette.color(for:)`) for a module without an icon, or with a refused one; a plain fill tile of the same size
// while nothing is known of it. Управление (A4) uses the same view.

/// The tile sizes of the web: 30 pt in rows, 44 pt in lists, 64 pt in headers.
enum TileSize {
    case row, list, header

    var side: CGFloat {
        switch self {
        case .row: 30
        case .list: 44
        case .header: 64
        }
    }

    /// The web's radii for these sizes (`--radius-sm`, `-md`, `-lg`).
    var radius: CGFloat {
        switch self {
        case .row: 8
        case .list: 12
        case .header: 16
        }
    }

    var glyph: CGFloat {
        switch self {
        case .row: 18
        case .list: 26
        case .header: 36
        }
    }
}

/// What a module's tile shows, from the hub's data (`HubRead.icons`, `HubRead.icon`): a screen names the icons of its
/// modules among its needs, so its tiles come with everything else on it.
@MainActor
enum ModuleIcon {
    enum Tile: Equatable {
        /// Not known yet: a plain tile.
        case loading
        /// The module's icon.
        case icon(UIImage)
        /// No icon, a refused one, or one that failed to load: blocks on the module's colour.
        case fallback
    }

    /// Decoded once: a tile is drawn with its pixels ready.
    private static let images = NSCache<NSString, UIImage>()

    static func tile(_ id: String, in data: HubData) -> Tile {
        guard let hashes = data[.icons] else { return data.isSettled(.icons) ? .fallback : .loading }
        guard let hash = hashes[id] else { return .fallback }
        if let png = data[.icon(id, hash: hash)], let image = image(hash, png) { return .icon(image) }
        return data.isSettled(.icon(id, hash: hash)) ? .fallback : .loading
    }

    private static func image(_ hash: String, _ png: Data) -> UIImage? {
        if let known = images.object(forKey: hash as NSString) { return known }
        guard let image = UIImage(data: png) else { return nil }
        let ready = image.preparingForDisplay() ?? image
        images.setObject(ready, forKey: hash as NSString)
        return ready
    }
}

/// A module's tile.
struct ModuleTileView: View {
    let id: String
    var size: TileSize = .list
    /// Dimmed for a service that is off.
    var dimmed = false

    @Environment(ActiveHub.self) private var hub
    @Environment(\.colorScheme) private var colorScheme
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: size.radius * tileScale.tileFactor, style: .continuous)
        Group {
            switch ModuleIcon.tile(id, in: hub.data) {
            case .loading:
                shape.fill(Color(.tertiarySystemFill))
            case .icon(let image):
                Image(uiImage: image)
                    .resizable()
                    .interpolation(.high)
                    .scaledToFill()
                    .clipShape(shape)
                    .overlay {
                        // The web's hairline edge, so a white icon keeps its shape on a white card.
                        shape.strokeBorder(colorScheme == .dark ? Color.white.opacity(0.15) : Color.black.opacity(0.1),
                                           lineWidth: 1)
                    }
            case .fallback:
                BlocksTile(color: TilePalette.color(for: id), size: size)
            }
        }
        .frame(width: size.side * tileScale.tileFactor, height: size.side * tileScale.tileFactor)
        .opacity(dimmed ? 0.5 : 1)
        .accessibilityHidden(true)
        // A screen that did not name this module's icon among its needs: it comes, but on its own.
        .task(id: id) { if !hub.data.isWhole(.tile(id)) { await hub.data.refresh(.tile(id)) } }
    }
}

/// The blocks glyph on a tile colour (the web's `ResourceTile`).
struct BlocksTile: View {
    let color: TileColor
    let size: TileSize
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1

    var body: some View {
        let factor = tileScale.tileFactor
        RoundedRectangle(cornerRadius: size.radius * factor, style: .continuous)
            .fill(color.swiftUI)
            .overlay {
                Image(systemName: "square.grid.2x2.fill")
                    .font(.system(size: size.glyph * 0.8 * factor, weight: .semibold))
                    .foregroundStyle(.white)
            }
            .frame(width: size.side * factor, height: size.side * factor)
            .accessibilityHidden(true)
    }
}

/// An assistant's tile (the web's `AssistantTile`): a neutral glyph on a tile colour, no brand artwork.
struct AssistantTile: View {
    let assistant: String
    var size: TileSize = .row
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1

    var body: some View {
        let factor = tileScale.tileFactor
        let look: (symbol: String, color: TileColor) = switch assistant {
        case "chatgpt": ("bubble.left.and.text.bubble.right.fill", .green)
        case "claude": ("sparkles", .orange)
        case "site": ("globe", .teal)
        default: ("message.fill", .gray)
        }
        RoundedRectangle(cornerRadius: size.radius * factor, style: .continuous)
            .fill(look.color.swiftUI)
            .overlay {
                Image(systemName: look.symbol)
                    .font(.system(size: size.glyph * 0.75 * factor, weight: .semibold))
                    .foregroundStyle(.white)
            }
            .frame(width: size.side * factor, height: size.side * factor)
            .accessibilityHidden(true)
    }
}

extension TileColor {
    /// The tile colour (the web uses the same value in light and dark).
    var swiftUI: Color {
        Color(UIColor { traits in
            let rgb = traits.userInterfaceStyle == .dark ? darkRGB : lightRGB
            return UIColor(red: CGFloat((rgb >> 16) & 0xFF) / 255, green: CGFloat((rgb >> 8) & 0xFF) / 255,
                           blue: CGFloat(rgb & 0xFF) / 255, alpha: 1)
        })
    }
}

/// A service's status capsule (the web's `StatusPill`): a dot in the status colour and the words, on the fill.
struct StatusCapsule: View {
    let look: ServiceLook
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        HStack(spacing: 6) {
            Circle().fill(look.tint).frame(width: 8, height: 8).accessibilityHidden(true)
            Text(look.words)
        }
        .font(.caption.weight(.semibold))
        .readableLineLimit(1)
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .background(Color(.tertiarySystemFill),
                    in: typeSize.isAccessibilitySize ? AnyShape(.rect(cornerRadius: 14)) : AnyShape(Capsule()))
        .fixedSize(horizontal: !typeSize.isAccessibilitySize, vertical: true)
    }
}

extension ServiceLook {
    /// The web's tones as the iOS system colours: success, warning, danger, gray.
    var tint: Color {
        switch self {
        case .ok: .green
        case .setup: .orange
        case .down: .red
        case .off: .gray
        }
    }
}
