import HubKit
import Observation
import SwiftUI
import UIKit

// A module's tile (IA §1.1 `ModuleTile`, the web's `components/ui/tile.tsx`), for every screen that shows a module:
// its own icon.png, rounded to the tile's radius with a hairline edge; blocks on the module's colour
// (`TilePalette.color(for:)`) for a module without an icon, or with a refused one; a plain fill tile of the same size
// while the list of icons loads. Управление (A4) uses the same view.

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

/// The module icons of one hub: the list of hashes (`GET /api/account/icons`), then each PNG, checked and cached by
/// HubKit (`ModuleIcons`, `IconCache`), read through the hub's call helper. One store per active hub, shared by every
/// tab (`ModuleIconStore.for(_:)`).
@Observable
@MainActor
final class ModuleIconStore {
    /// What a tile shows.
    enum Tile: Equatable {
        /// The list of icons is loading: a plain tile.
        case loading
        /// The module's icon.
        case icon(UIImage)
        /// No icon, a refused one, or one that failed to load: blocks on the module's colour.
        case fallback
    }

    /// Module id → icon hash; nil until the list is read (or while it can't be).
    private(set) var hashes: [String: String]?
    private var images: [String: UIImage] = [:]
    private var failed: Set<String> = []
    private var fetching: Set<String> = []
    private var listFailed = false
    private weak var hub: ActiveHub?

    /// The app's icon cache: on disk in Caches, shared by every hub (entries are checked by their hash).
    static let cache = IconCache(directory: IconCache.defaultDirectory())

    private static var stores: [HubOrigin: (hub: ObjectIdentifier, store: ModuleIconStore)] = [:]

    /// The store of the active hub (a new one when the hub was switched, or connected again).
    static func `for`(_ hub: ActiveHub) -> ModuleIconStore {
        if let kept = stores[hub.origin], kept.hub == ObjectIdentifier(hub) { return kept.store }
        let store = ModuleIconStore(hub: hub)
        stores[hub.origin] = (ObjectIdentifier(hub), store)
        return store
    }

    init(hub: ActiveHub) {
        self.hub = hub
    }

    /// What the tile of module `id` shows now.
    func tile(_ id: String) -> Tile {
        guard let hashes else { return listFailed ? .fallback : .loading }
        guard let hash = hashes[id], !failed.contains(hash) else { return .fallback }
        if let image = images[hash] { return .icon(image) }
        // The icon is on its way: the plain tile, so the blocks do not flash before it.
        return .loading
    }

    /// Reads the list of icons once (again with `force`, e.g. on pull to refresh); tiles asking at the same time share
    /// one read. A list from the snapshot is read again once, quietly.
    func loadList(force: Bool = false) async {
        if let listTask { return await listTask.value }
        guard let hub, force || !listRead else { return }
        let task = Task {
            do {
                let fresh = try await hub.call { try await $0.moduleIcons() }.filter { IconCache.isHash($0.value) }
                if fresh != hashes { hashes = fresh }
                listRead = true
                listFailed = false
                hub.keep { $0.icons = fresh }
            } catch {
                if hashes == nil { listFailed = true }
            }
        }
        listTask = task
        await task.value
        listTask = nil
    }

    private var listTask: Task<Void, Never>?
    /// The list was read from the hub (not only taken from the snapshot).
    private var listRead = false

    /// The list from the snapshot, and the icons the disk cache holds put in memory, so the tiles draw at once (the
    /// launch from the snapshot does this before the tabs show). Nothing when the list is known already.
    func seed(_ list: [String: String]?) async {
        guard hashes == nil, let list else { return }
        let valid = list.filter { IconCache.isHash($0.value) }
        for hash in Set(valid.values) where images[hash] == nil {
            if let data = await Self.cache.icon(hash: hash), let image = UIImage(data: data) { images[hash] = image }
        }
        if hashes == nil { hashes = valid }
    }

    /// Fetches module `id`'s icon when the list names one that is not here yet.
    func loadIcon(_ id: String) async {
        guard let hub, let hash = hashes?[id], images[hash] == nil, !failed.contains(hash), !fetching.contains(hash)
        else { return }
        fetching.insert(hash)
        defer { fetching.remove(hash) }
        let data = try? await hub.call { api in
            try await ModuleIcons(api: api, cache: Self.cache).icon(moduleID: id, hash: hash)
        }
        if let data, let image = UIImage(data: data) {
            images[hash] = image
        } else {
            failed.insert(hash)
        }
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
        let store = ModuleIconStore.for(hub)
        let shape = RoundedRectangle(cornerRadius: size.radius * tileScale.tileFactor, style: .continuous)
        Group {
            switch store.tile(id) {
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
        .task(id: store.hashes?[id]) {
            await store.loadList()
            await store.loadIcon(id)
        }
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
