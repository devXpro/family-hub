import HubKit
import SwiftUI

// Small pieces every screen package uses (IA §1.1). Keep them small.

// MARK: Text

extension Text {
    /// Localized words shown as they are: no Markdown, so an address in them is not turned into a link.
    init(plain resource: LocalizedStringResource) {
        self.init(verbatim: String(localized: resource))
    }
}

// MARK: The accent's buttons

extension View {
    /// The words on a filled accent button: always white, as on the web's `--accent-fill`.
    func onAccent() -> some View {
        foregroundStyle(Color.white)
    }

    /// A prominent button filled with the web's `--accent-fill` (the `AccentFill` colour).
    func accentFilledButton() -> some View {
        buttonStyle(.glassProminent).tint(Color("AccentFill"))
    }
}

// MARK: Errors

extension View {
    /// An error of the screen's own action as an alert titled «Не получилось» (IA §8.1): a `HubError` in the web's
    /// words, anything else as the generic text. `CancellationError` is never shown (the action was dropped).
    func errorAlert(_ error: Binding<(any Error)?>) -> some View {
        modifier(ErrorAlertModifier(error: error))
    }
}

private struct ErrorAlertModifier: ViewModifier {
    @Binding var error: (any Error)?
    @Environment(ActiveHub.self) private var hub: ActiveHub?

    func body(content: Content) -> some View {
        content
            .alert(Text(L.errorTitle), isPresented: shown) {
                Button(role: .cancel) {} label: { Text(L.ok) }
            } message: {
                Text(ErrorWords.text(for: error))
            }
            // An error becomes visible: the failure haptic (a swallowed one stays silent).
            .sensoryFeedback(.error, trigger: shown.wrappedValue) { _, isShown in isShown }
            // A hub that does not answer is the banner's to say (G2, G3), not an alert's.
            .onChange(of: bannerSaysIt) { _, says in
                if says { error = nil }
            }
    }

    private var bannerSaysIt: Bool {
        (error as? HubError)?.isConnectivity == true && hub?.connection.problem != nil
    }

    private var shown: Binding<Bool> {
        Binding(get: { error != nil && !(error is CancellationError) && !bannerSaysIt },
                set: { if !$0 { error = nil } })
    }
}

/// The words for any error.
enum ErrorWords {
    static func text(for error: (any Error)?) -> String {
        // A module's refusal of a tab action is its own sentence for the person, shown as plain text.
        if let refusal = (error as? HubError)?.refusal { return refusal }
        if let error = error as? HubError { return error.localizedText }
        return String(localized: L.errorGeneric)
    }
}

/// A screen's error in its own place (IA's `ErrorState`): the words and «Повторить».
struct ErrorStateView: View {
    let error: any Error
    let retry: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label { Text(L.errorTitle) } icon: { Image(systemName: "exclamationmark.triangle") }
        } description: {
            Text(ErrorWords.text(for: error))
        } actions: {
            Button(action: retry) { Text(L.retry) }
                .buttonStyle(.glass)
        }
    }
}

/// What the public demo says for a form or action it does not have (`HubError.isDemoRefusal`): a calm, final state, an
/// info glyph, what is missing, one line why, and a single «Got it» that closes the sheet. No retry: it would refuse
/// again.
struct DemoRefusalView: View {
    let close: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label { Text(L.Demo.refusalTitle) } icon: { Image(systemName: "info.circle") }
        } description: {
            Text(L.Demo.refusalText)
        } actions: {
            Button(action: close) { Text(L.Demo.refusalOK) }
                .buttonStyle(.glass)
                .accessibilityIdentifier("demo.refusal.ok")
        }
    }
}

/// G6: the person has no access to this section (a first read answered `forbidden`).
struct NoAccessView: View {
    let home: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label { Text(L.noAccessTitle) } icon: { Image(systemName: "lock.fill") }
        } description: {
            Text(L.noAccessText)
        } actions: {
            Button(action: home) { Text(L.goHome) }
                .buttonStyle(.glass)
        }
    }
}

// MARK: Loading

/// A screen's first read (G1): nothing for 150 ms, then redacted placeholder rows. Inside a `LoadingGate` the gate
/// says when they show (and keeps them at least 300 ms); alone they time themselves.
struct LoadingRows: View {
    var count = 3
    /// Set by a `LoadingGate`; nil: the rows' own 150 ms timer.
    var gated: Bool?
    @State private var timed = false

    private var shows: Bool { gated ?? timed }

    var body: some View {
        List {
            if shows {
                ForEach(0..<count, id: \.self) { _ in
                    Label { Text(verbatim: "Placeholder row text") } icon: { Image(systemName: "square.fill") }
                }
                .redacted(reason: .placeholder)
            }
        }
        .task {
            guard gated == nil else { return }
            try? await Task.sleep(for: ScreenTiming.threshold)
            timed = true
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(L.loading))
    }
}

/// A screen's first read with the placeholder's timing (`ScreenTiming`): a read under 150 ms goes straight from
/// nothing to `content`; a longer one shows `placeholder`, which then stays at least 300 ms, so it never flashes.
/// `content` is drawn once `isLoading` is off (the data, the error state or the empty state).
struct LoadingGate<Content: View, Placeholder: View>: View {
    let isLoading: Bool
    @ViewBuilder var content: () -> Content
    /// The placeholder; `shows` is off for the first 150 ms (the screen stays empty).
    @ViewBuilder var placeholder: (_ shows: Bool) -> Placeholder
    /// When the placeholder appeared; nil while it is not shown.
    @State private var shownAt: ContinuousClock.Instant?

    var body: some View {
        Group {
            // Held while the placeholder has not been up for its minimum time, even once the read is done.
            if isLoading || shownAt != nil {
                placeholder(shownAt != nil)
            } else {
                content()
            }
        }
        .task(id: isLoading) {
            if isLoading {
                guard shownAt == nil else { return }
                try? await Task.sleep(for: ScreenTiming.threshold)
                guard !Task.isCancelled else { return }
                shownAt = .now
                FlickerProbe.placeholder(shown: true)
            } else if let shownAt {
                let hold = ScreenTiming.remainingHold(shownFor: shownAt.duration(to: .now))
                if hold > .zero { try? await Task.sleep(for: hold) }
                guard !Task.isCancelled else { return }
                FlickerProbe.placeholder(shown: false, after: shownAt.duration(to: .now))
                self.shownAt = nil
            }
        }
    }
}

extension LoadingGate where Placeholder == LoadingRows {
    /// The gate with the redacted placeholder rows.
    init(isLoading: Bool, count: Int = 3, @ViewBuilder content: @escaping () -> Content) {
        self.init(isLoading: isLoading, content: content) { LoadingRows(count: count, gated: $0) }
    }
}

// MARK: The success capsule (IA decision 4)

/// The capsule over the tab bar for two seconds, announced to VoiceOver, with a success haptic.
struct ToastOverlay: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack {
            if let toast = model.toast {
                Label(toast.text, systemImage: toast.symbol)
                    .font(.subheadline.weight(.semibold))
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    .glassEffect(.regular, in: .capsule)
                    .padding(.horizontal, 24)
                    .padding(.bottom, 96)
                    .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
                    .task(id: toast.id) {
                        UIAccessibility.post(notification: .announcement, argument: toast.text)
                        try? await Task.sleep(for: .seconds(toast.seconds))
                        if model.toast?.id == toast.id { model.toast = nil }
                    }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
        .allowsHitTesting(false)
        .calmAnimation(.smooth(duration: 0.3), value: model.toast)
        .sensoryFeedback(trigger: model.toast?.id) { _, new in new == nil ? nil : model.toast?.haptic }
    }
}

// MARK: Links close sheets

extension View {
    /// Closes a sheet when a link arrives (IA §3.1: "a link inside an open sheet closes it first"). Put it on the
    /// view that presents the sheet, with the sheet's flag.
    func closesOnLink(_ isPresented: Binding<Bool>) -> some View {
        modifier(ClosesOnLink(isPresented: isPresented))
    }
}

private struct ClosesOnLink: ViewModifier {
    @Environment(AppModel.self) private var model
    @Binding var isPresented: Bool

    func body(content: Content) -> some View {
        content.onChange(of: model.linkEpoch) { isPresented = false }
    }
}

// MARK: The onboarding's parts

/// The app's icon in a soft glow (IA `Halo`), there with its text.
struct HaloIcon: View {
    var size: CGFloat = 88
    var symbol: String?
    var tint: Color = .accentColor
    @Environment(\.colorScheme) private var colorScheme

    /// The web's `--halo-mix`: 34 % in the dark theme, 22 % in the light one.
    private var haloMix: Double { colorScheme == .dark ? 0.34 : 0.22 }

    var body: some View {
        ZStack {
            Circle()
                .fill(RadialGradient(colors: [tint.opacity(haloMix), tint.opacity(0)], center: .center,
                                     startRadius: size * 0.2, endRadius: size * 1.1))
                .frame(width: size * 2.2, height: size * 2.2)
            if let symbol {
                Image(systemName: symbol)
                    .font(.system(size: size * 0.5, weight: .medium))
                    .foregroundStyle(tint)
                    .frame(width: size, height: size)
                    .glassEffect(.regular, in: .circle)
            } else {
                Image("HubIcon")
                    .resizable()
                    .frame(width: size, height: size)
                    .clipShape(.rect(cornerRadius: size * 0.225, style: .continuous))
                    .shadow(color: .black.opacity(0.18), radius: 12, y: 6)
            }
        }
        .frame(height: size * 1.6)
        .accessibilityHidden(true)
    }
}

/// The hub's address under a title (`ios.link.hub`), in monospace. `prominent` is for the screens that ask the person
/// to confirm the address before anything opens: the address alone, large and selectable.
struct HubAddressLine: View {
    let origin: HubOrigin
    var prominent = false

    var body: some View {
        if prominent {
            Text(verbatim: origin.string)
                .font(.title3.monospaced().weight(.semibold))
                .foregroundStyle(.primary)
                .multilineTextAlignment(.center)
                .textSelection(.enabled)
                .padding(14)
                .frame(maxWidth: .infinity)
                .glassEffect(.regular, in: .rect(cornerRadius: 14))
        } else {
            line
        }
    }

    private var line: some View {
        Text(plain: L.linkHub(origin.string))
            .font(.footnote.monospaced())
            .foregroundStyle(.secondary)
            .multilineTextAlignment(.center)
            .textSelection(.enabled)
    }
}

extension View {
    /// A spinner in this view's own place while `on`: the control it is in keeps its size.
    func spins(_ on: Bool) -> some View {
        opacity(on ? 0 : 1).overlay { if on { ProgressView() } }
    }
}

/// The filled button at the bottom of an onboarding screen. Busy, its symbol (without one, its words) spins in place.
struct PrimaryButton: View {
    let title: LocalizedStringResource
    var symbol: String?
    var busy = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                if let symbol { Image(systemName: symbol).spins(busy) }
                Text(title).spins(busy && symbol == nil)
            }
            .font(.headline)
            .frame(maxWidth: .infinity, minHeight: 30)
            .onAccent()
        }
        .accentFilledButton()
        .controlSize(.large)
        .disabled(busy)
    }
}

/// The progress dots of a joining flow.
struct ProgressDots: View {
    let current: Int
    let total: Int

    var body: some View {
        HStack(spacing: 8) {
            ForEach(1...max(total, 1), id: \.self) { n in
                Capsule()
                    .fill(n == current ? Color.accentColor : Color.secondary.opacity(0.35))
                    .frame(width: n == current ? 20 : 8, height: 8)
            }
        }
        .calmAnimation(value: current)
        .accessibilityElement()
        .accessibilityLabel(Text(L.step(current, total)))
    }
}

/// An onboarding screen's column: the content centred, the buttons in a bar above the safe area. Nothing that comes
/// later moves the content: a note lies over it, above the buttons, and a page with a text field starts at the top,
/// where the keyboard does not reach.
struct OnboardingPage<Content: View, Buttons: View>: View {
    /// What went wrong, or what the person did; nil: nothing to say.
    var note: OnboardingNote?
    /// The page has a text field.
    var types = false
    @ViewBuilder let content: Content
    @ViewBuilder let buttons: Buttons
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if typeSize.isAccessibilitySize {
            // The buttons are too tall for a bar above the safe area: they scroll with the content.
            ScrollView {
                VStack(spacing: 16) {
                    content
                    buttonColumn.padding(.top, 8)
                }
                .frame(maxWidth: 420)
                .padding(.horizontal, 24)
                .padding(.vertical, 24)
                .frame(maxWidth: .infinity)
            }
            .scrollBounceBehavior(.basedOnSize)
        } else {
            ScrollView {
                VStack(spacing: 16) {
                    content
                }
                .frame(maxWidth: 420)
                .padding(.horizontal, 24)
                .padding(.vertical, 24)
                .frame(maxWidth: .infinity)
            }
            .scrollBounceBehavior(.basedOnSize)
            .defaultScrollAnchor(types ? .top : .center)
            .safeAreaInset(edge: .bottom) {
                buttonColumn
                    .overlay(alignment: .top) {
                        // Its end 12 pt above the buttons, whatever its height.
                        if let note { note.padding(.horizontal, 24).alignmentGuide(.top) { $0[.bottom] + 12 } }
                    }
                    .padding(.bottom, 8)
            }
        }
    }

    private var buttonColumn: some View {
        VStack(spacing: 12) {
            // The buttons scroll with the content here: the note has a row of its own.
            if typeSize.isAccessibilitySize, let note { note }
            buttons
        }
        .frame(maxWidth: 420)
        .padding(.horizontal, typeSize.isAccessibilitySize ? 0 : 24)
    }
}

/// A short line over an onboarding's buttons, on the page's own colour where it lies over the text.
struct OnboardingNote: View {
    let text: LocalizedStringResource
    var isError = true

    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(isError ? Color.dangerText : Color.secondary)
            .multilineTextAlignment(.center)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 8)
            .background(Color(.systemBackground), in: .rect(cornerRadius: 8))
    }
}

/// A title and text pair of an onboarding screen.
struct OnboardingHeading: View {
    let title: Text
    var text: Text?

    var body: some View {
        VStack(spacing: 10) {
            title
                .font(.title.bold())
                .multilineTextAlignment(.center)
                .accessibilityAddTraits(.isHeader)
            if let text {
                text
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}
