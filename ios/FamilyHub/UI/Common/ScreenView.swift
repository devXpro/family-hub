import HubKit
import SwiftUI

// How every screen of the app is drawn («Screen = one frame», docs/DESIGN.md §4.1). A screen never shows a part of
// itself and never asks the hub:
//
// - `Screen` (HubKit, `Screens.swift`) names everything it draws; `ActiveHub.data` reads that and shows it in one change.
// - `WholeScreen` reads the screen when it is shown, when the app comes back and every `poll`, and says how much of it
//   there is to draw (`ScreenPhase`). The title, the toolbar and the rows all hang on that one value.
// - A screen on show changes once per read, as one picture (`Dissolve`); what the person does moves (`calmChange`).
// - `ScreenLink` opens a screen: the push waits for it a moment, then goes with its still bars, never with an empty page.
//
// A screen of rows is one `List` in every phase: its rows change, the list stays (a list that is swapped for another
// starts again with its large title and its scroll position).

extension Animation {
    /// How a screen on show follows what the person did on it (a row leaves the list): one calm move, a short fade with
    /// Reduce Motion.
    @MainActor static var calmChange: Animation {
        UIAccessibility.isReduceMotionEnabled ? .easeOut(duration: 0.15) : .smooth(duration: 0.3)
    }
}

/// How a screen on show takes newer data that nobody asked for with a finger (the app came back, a poll): the picture
/// fades into the new one as a whole. No row slides under the eye.
@MainActor
enum Dissolve {
    static func run(_ change: () -> Void) {
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            .first { $0.activationState == .foregroundActive }
        // While a finger, a push or a sheet moves the screen the old picture would stand still over it. Under a sheet nobody
        // sees the change.
        guard let window = scene?.keyWindow, RunLoop.main.currentMode != .tracking,
              window.rootViewController?.presentedViewController == nil, !isMoving(window.rootViewController) else {
            withTransaction(Transaction(animation: nil), change)
            return
        }
        UIView.transition(with: window, duration: 0.22,
                          options: [.transitionCrossDissolve, .allowUserInteraction, .beginFromCurrentState]) {
            withTransaction(Transaction(animation: nil), change)
            window.layoutIfNeeded()
        }
    }

    /// A push, a pop or a sheet of this controller, or of one in or over it, is under way.
    private static func isMoving(_ controller: UIViewController?) -> Bool {
        guard let controller else { return false }
        return controller.transitionCoordinator != nil || controller.children.contains(where: isMoving)
            || isMoving(controller.presentedViewController)
    }
}

/// How much of a screen there is to draw.
enum ScreenPhase: Equatable {
    /// Not all of it is known yet: nothing, for the first 150 ms.
    case blank
    /// Still bars in the screen's own shape, for at least 300 ms.
    case bars
    /// Everything.
    case whole
}

/// The timing of a screen's first frame (`ScreenTiming`): nothing for 150 ms, then still bars for at least 300 ms, then
/// the whole screen, and never back. What is known already is drawn in the first frame, be it the last launch's: a tab that
/// is chosen is there at once, and newer data fades in.
struct Gate<Content: View>: View {
    /// Everything the screen draws is known.
    let isWhole: Bool
    /// Still bars stand in for it when it takes longer. Off where the wait has an end of its own, before which there is
    /// something to draw (the launch from a snapshot).
    var hasBars = true
    /// When somebody began to wait for it: a push that waited already comes with the bars.
    var waitingSince: ContinuousClock.Instant?
    @ViewBuilder let content: (ScreenPhase) -> Content
    @State private var barsSince: ContinuousClock.Instant?
    @State private var isDrawn = false

    private struct Known: Equatable {
        var whole: Bool
        var bars: Bool
    }

    private var phase: ScreenPhase {
        if isDrawn { return .whole }
        if barsSince != nil { return .bars }
        if isWhole { return .whole }
        return hasBars && blankLeft <= .zero ? .bars : .blank
    }

    private var blankLeft: Duration {
        ScreenTiming.threshold - (waitingSince?.duration(to: .now) ?? .zero)
    }

    var body: some View {
        content(phase)
            // The bars are hidden from VoiceOver; this is what it finds in their place. Nothing is drawn, and it is small:
            // it covers no button of the screen.
            .overlay {
                if phase == .bars {
                    Color.clear
                        .frame(width: 120, height: 44)
                        .allowsHitTesting(false)
                        .accessibilityElement()
                        .accessibilityLabel(Text(L.loading))
                }
            }
            .task(id: Known(whole: isWhole, bars: hasBars)) { await settle() }
    }

    private func settle() async {
        guard !isDrawn else { return }
        if isWhole {
            if let barsSince {
                let hold = ScreenTiming.remainingHold(shownFor: barsSince.duration(to: .now))
                if hold > .zero { try? await Task.sleep(for: hold) }
                guard !Task.isCancelled else { return }
                FlickerProbe.placeholder(shown: false, after: barsSince.duration(to: .now))
            }
            isDrawn = true
            barsSince = nil
            return
        }
        guard hasBars, barsSince == nil else { return }
        if blankLeft > .zero { try? await Task.sleep(for: blankLeft) }
        guard !Task.isCancelled else { return }
        barsSince = .now
        FlickerProbe.placeholder(shown: true)
    }
}

/// Runs `read` every `every` while the app is in front, until its task is cancelled. Whether it is in front is asked each
/// time: an environment value (`scenePhase`) that a task took along when it began never changes for it.
@MainActor
func pace(every: Duration, isFront: () -> Bool = { UIApplication.shared.applicationState == .active },
          _ read: () async -> Void) async {
    while !Task.isCancelled {
        try? await Task.sleep(for: every)
        if !Task.isCancelled, isFront() { await read() }
    }
}

/// Answers of a screen that move while it shows, read at their own pace beside the rest of it.
struct LiveRead: Equatable {
    let screen: Screen
    let every: Duration
}

/// A screen made of the hub's answers. `content` draws it for a phase; in `.whole` everything `screen` names is there.
struct WholeScreen<Content: View>: View {
    let screen: Screen
    /// How often it is read while it shows and the app is in front.
    var poll: Duration?
    /// What of it is read more often than the rest.
    var live: LiveRead?
    /// What it draws that is not the hub's (a permission, the Keychain): waited for with the first frame, and looked at
    /// again with every read.
    var also: (@MainActor () async -> Void)?
    /// What `also` looks at is known already, from before the screen.
    var knowsAlso = false
    @ViewBuilder let content: (ScreenPhase) -> Content

    @Environment(ActiveHub.self) private var hub
    @State private var hasAlso = false
    /// A read failed for another reason than the connection while the screen shows what it had: said once.
    @State private var told = false
    @State private var error: (any Error)?

    var body: some View {
        let data = hub.data
        Gate(isWhole: data.isWhole(screen) && (also == nil || knowsAlso || hasAlso), waitingSince: data.waitingSince(screen)) { phase in
            if phase == .whole, let failure = data.failure(of: screen) {
                ErrorStateView(error: failure) { Task { await read(.zero) } }
            } else {
                content(phase)
            }
        }
        .refreshable { await read(.zero) }
        .onAppear { hub.data.shows(screen, true) }
        .onDisappear { hub.data.shows(screen, false) }
        // Shown, or the app came back (the hub answers again): read, unless that was a moment ago.
        .task(id: hub.refreshEpoch) {
            await read(.seconds(10))
            if let poll { await pace(every: poll) { await read(.zero) } }
        }
        .task(id: live) {
            guard let live else { return }
            await hub.data.refresh(live.screen, maxAge: live.every)
            await pace(every: live.every) { await hub.data.refresh(live.screen, maxAge: .zero) }
        }
        .errorAlert($error)
    }

    private func read(_ maxAge: Duration) async {
        let local = also.map { also in
            Task {
                await also()
                hasAlso = true
            }
        }
        let errors = await hub.data.refresh(screen, maxAge: maxAge)
        await local?.value
        if errors.isEmpty {
            told = false
        } else if !told, let refusal = errors.first(where: { ($0 as? HubError)?.isConnectivity != true }) {
            told = true
            error = refusal
        }
    }
}

// MARK: Opening a screen

/// Puts a page on the stack around a screen. Equal for the same stack: a bare closure is never equal to the last one, so
/// every change of the stack's view would draw all its rows again.
struct OpenScreen: Equatable {
    let stack: UUID
    let push: @MainActor (any Hashable) -> Void

    static func == (a: OpenScreen, b: OpenScreen) -> Bool { a.stack == b.stack }
}

extension EnvironmentValues {
    /// How a page is put on the stack a view is in.
    @Entry var openScreen: OpenScreen?
}

/// A row that opens a page of its stack. The push waits until the page is whole, at most `ScreenTiming.pushHold`.
struct ScreenLink<Label: View>: View {
    /// The page's value on the stack.
    let value: any Hashable
    /// What the page draws; nil: nothing of the hub's.
    let screen: Screen?
    @ViewBuilder let label: Label
    @Environment(\.openScreen) private var openScreen
    @Environment(ActiveHub.self) private var hub
    @State private var opening = false

    init(_ value: any Hashable, screen: Screen?, @ViewBuilder label: () -> Label) {
        self.value = value
        self.screen = screen
        self.label = label()
    }

    var body: some View {
        Button {
            guard !opening else { return }
            Task { await open() }
        } label: {
            HStack(spacing: 8) {
                label.frame(maxWidth: .infinity, alignment: .leading)
                RowChevron()
            }
            .contentShape(.rect)
        }
        .foregroundStyle(.primary)
    }

    private func open() async {
        opening = true
        defer { opening = false }
        if let screen { await hub.data.wait(for: screen, atMost: ScreenTiming.pushHold) }
        openScreen?.push(value)
    }
}

// MARK: The still bars of a list

/// Rows of still bars for a list: a tile, one or two bars, and a short one at the end.
struct BarRows: View {
    var count = 3
    /// The side of the tile; nil: none.
    var tile: CGFloat? = 30
    var lines = 1
    /// A short bar at the row's end (a value, a status).
    var ends = false
    /// Where the widths start: two sections of a screen do not look the same.
    var seed = 0

    var body: some View {
        ForEach(0..<count, id: \.self) { i in
            HStack(spacing: 12) {
                if let tile {
                    RoundedRectangle(cornerRadius: tile * 0.26, style: .continuous).fill(Color(.systemFill))
                        .frame(width: tile, height: tile)
                }
                VStack(alignment: .leading, spacing: 9) {
                    SkeletonBar(width: SkeletonWidths.title(i + seed))
                    if lines > 1 { SkeletonBar(width: [196, 148, 216][(i + seed) % 3], height: 10) }
                }
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
                Spacer(minLength: 0)
                if ends { SkeletonBar(width: 44) }
            }
            .frame(minHeight: max(tile ?? 0, lines > 1 ? 38 : 22))
            .padding(.vertical, 4)
        }
        .accessibilityHidden(true)
    }
}

/// A section's header as a still bar.
struct BarHeader: View {
    var seed = 0

    var body: some View { SkeletonBar(width: SkeletonWidths.header(seed), height: 10).accessibilityHidden(true) }
}
