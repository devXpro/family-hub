import AVFoundation
import HubKit
import SwiftUI
import VisionKit

/// The scan layout (DESIGN.md §8.9, a generic rule with no flag): a form whose only field is a required `text` field
/// with `scan: qr` (`ModuleForm.scanLayoutField`) opens on a live viewfinder with corner brackets and no keyboard,
/// over «Point the camera at the QR code», the form's description and «Enter the code manually». A recognised code
/// submits by itself. For a receiver's code (`pins: receiver`) a QR that is not one is ignored with a short hint, and
/// the code typed by hand is grouped in fours, takes only A–Z and 2–7, has a paste button and submits at its 16th
/// character. A refusal shows the module's sentence over the camera for 2 s, then the camera resumes. With no camera
/// to use, or with VoiceOver on, the sheet opens on the code entry.
struct ScanFormView: View {
    let form: ModuleFormModel
    let field: FormField
    /// Sends the form (the sheet takes the outcome).
    let submit: () async -> Void
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @State private var started = false

    var body: some View {
        Group {
            switch form.scanMode {
            case .camera: ScanCameraView(form: form, field: field, submit: submit)
            case .code:
                ScanCodeView(form: form, field: field, submit: submit)
                    // A field that became a receiver's code: the view's own copy of the hub's text goes with it.
                    .id(field.pinsReceiver)
            }
        }
        .onAppear {
            guard !started else { return }
            started = true
            form.scanMode = ModuleFormModel.startMode(cameraUsable: ScanCamera.isUsable, voiceOver: voiceOver)
        }
    }
}

/// Whether the scan layout's camera can be used here.
enum ScanCamera {
    /// VisionKit can scan here and the camera is not denied (not asked yet counts: the sheet asks). DEBUG `-fakeScan`
    /// stands in for a camera (the simulator has none).
    @MainActor static var isUsable: Bool {
        FieldScan.isOffered && (FieldScan.fakeText != nil || CameraAccess.current != .denied)
    }
}

/// The camera: the viewfinder, the guide, the words under it and the way to type the code.
private struct ScanCameraView: View {
    let form: ModuleFormModel
    let field: FormField
    let submit: () async -> Void
    @State private var access = CameraAccess.current
    /// «That's not the right QR code», for a moment.
    @State private var wrong = false
    /// The code being sent and checked.
    @State private var checking: String?
    /// The module's refusal, over the camera for 2 s.
    @State private var refusal: String?
    @State private var recognized = 0

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                viewfinder
                    .frame(height: 300)
                    .frame(maxWidth: .infinity)
                    .clipShape(RoundedRectangle(cornerRadius: 24, style: .continuous))
                    .overlay { ScanBrackets().allowsHitTesting(false) }
                    .overlay { states }
                    .padding(.horizontal, 20)
                    .accessibilityElement(children: .contain)
                Text(L.Forms.scanTitle)
                    .font(.headline)
                    .multilineTextAlignment(.center)
                    .padding(.top, 20)
                    .padding(.horizontal, 24)
                    .accessibilityAddTraits(.isHeader)
                if let description = form.formDescription {
                    Text(verbatim: description)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .readableLineLimit(2)
                        .padding(.top, 6)
                        .padding(.horizontal, 24)
                }
                Button { form.scanMode = .code } label: {
                    Label { Text(L.Forms.scanManual) } icon: { Image(systemName: "keyboard") }
                        .font(.subheadline.weight(.semibold))
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .padding(.top, 8)
                .padding(.horizontal, 24)
                .accessibilityIdentifier("scan.manual")
            }
            .padding(.top, 4)
            .padding(.bottom, 16)
        }
        .scrollBounceBehavior(.basedOnSize)
        .sensoryFeedback(.success, trigger: recognized)
        .task {
            guard FieldScan.fakeText == nil, access == .notDetermined else { return }
            access = await AVCaptureDevice.requestAccess(for: .video) ? .allowed : .denied
            if access == .denied { form.scanMode = .code }
        }
    }

    @ViewBuilder private var viewfinder: some View {
        if FieldScan.fakeText != nil {
            // DEBUG `-fakeScan`: a stand-in camera; a tap is a scan of the fake text.
            FakeViewfinder { if let fake = FieldScan.fakeText { read(fake) } }
        } else if access == .allowed {
            QRScannerView(highlights: false) { read($0) }
                .accessibilityLabel(Text(L.Forms.scanViewfinder))
        } else {
            Color.black
        }
    }

    /// What lies over the camera: the wrong-code hint, the check of a code, or the module's refusal.
    @ViewBuilder private var states: some View {
        if let checking {
            ZStack {
                Color.black.opacity(0.55)
                VStack(spacing: 10) {
                    ProgressView().tint(.white).controlSize(.large)
                    Text(verbatim: field.pinsReceiver ? ReceiverCode.grouped(ReceiverCode.normalized(checking)) : checking)
                        .font(.title3.monospaced())
                        .foregroundStyle(.white)
                        .lineLimit(2)
                        .minimumScaleFactor(0.6)
                    Text(L.Forms.scanChecking).font(.footnote).foregroundStyle(.white.opacity(0.8))
                }
                .padding(16)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("scan.checking")
        } else if let refusal {
            ZStack {
                Color.black.opacity(0.55)
                Label {
                    Text(verbatim: refusal).foregroundStyle(.white)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Color.warningText)
                }
                .font(.footnote)
                .padding(20)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("scan.refused")
        } else if wrong {
            VStack {
                Spacer()
                Text(L.Forms.scanWrong)
                    .font(.footnote.weight(.semibold))
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .glassEffect(.regular, in: .capsule)
                    .padding(.bottom, 14)
            }
            .transition(.opacity)
            .accessibilityIdentifier("scan.wrong")
        }
    }

    /// A code the camera read: a receiver's code that isn't one is ignored with a hint; any other is sent at once.
    private func read(_ text: String) {
        guard checking == nil, refusal == nil, !form.saving else { return }
        if field.pinsReceiver && !ModuleFormModel.isReceiverCode(text) {
            withAnimation { wrong = true }
            AccessibilityNotification.Announcement(String(localized: L.Forms.scanWrong)).post()
            Task {
                try? await Task.sleep(for: .milliseconds(1500))
                withAnimation { wrong = false }
            }
            return
        }
        wrong = false
        recognized += 1
        form.enter(field.pinsReceiver ? ReceiverCode.normalized(text) : text, in: field)
        form.markScanned()
        checking = text
        Task {
            await submit()
            checking = nil
            // Still here: the module refused it. Its sentence shows for 2 s, then the camera reads again.
            guard form.stage == .fields, let problem = form.problem else { return }
            refusal = problem.text
            try? await Task.sleep(for: .seconds(2))
            refusal = nil
            form.clearProblem()
            form.values[field.key] = ""
            form.markTyped()
        }
    }
}

/// The guide over the viewfinder: four corner brackets on a centred 220 pt square, 4 pt strokes 32 pt long with a
/// 12 pt radius, white at 90 %.
struct ScanBrackets: View {
    var body: some View {
        Canvas { context, size in
            let side: CGFloat = 220, length: CGFloat = 32, radius: CGFloat = 12
            let x = (size.width - side) / 2, y = (size.height - side) / 2
            var path = Path()
            for (cx, cy, dx, dy) in [(x, y, 1.0, 1.0), (x + side, y, -1.0, 1.0), (x, y + side, 1.0, -1.0),
                                     (x + side, y + side, -1.0, -1.0)] {
                path.move(to: CGPoint(x: cx, y: cy + dy * length))
                path.addLine(to: CGPoint(x: cx, y: cy + dy * radius))
                path.addArc(tangent1End: CGPoint(x: cx, y: cy), tangent2End: CGPoint(x: cx + dx * radius, y: cy),
                            radius: radius)
                path.addLine(to: CGPoint(x: cx + dx * length, y: cy))
            }
            context.stroke(path, with: .color(.white.opacity(0.9)),
                           style: StrokeStyle(lineWidth: 4, lineCap: .round, lineJoin: .round))
        }
        .accessibilityHidden(true)
    }
}

/// DEBUG `-fakeScan`: a dim room with a QR code in it, for the simulator; a tap reads the fake text.
struct FakeViewfinder: View {
    let scan: () -> Void

    var body: some View {
        ZStack {
            RadialGradient(colors: [Color(white: 0.27), Color(white: 0.06)], center: .center, startRadius: 10,
                           endRadius: 260)
            Image(systemName: "qrcode")
                .font(.system(size: 120, weight: .regular))
                .foregroundStyle(.black)
                .padding(14)
                .background(Color(white: 0.85), in: .rect(cornerRadius: 8))
                .rotationEffect(.degrees(-3))
                .blur(radius: 0.6)
        }
        .contentShape(Rectangle())
        .onTapGesture(perform: scan)
        .accessibilityElement()
        .accessibilityLabel(Text(L.Forms.scanViewfinder))
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("scan.viewfinder")
    }
}

/// The code typed by hand: the field (grouped in fours for a receiver's code, with a paste button), how much of it is
/// typed, the module's refusal, and the way back to the camera.
private struct ScanCodeView: View {
    let form: ModuleFormModel
    let field: FormField
    let submit: () async -> Void
    @State private var typed = ""
    @State private var focus: String?
    @Environment(\.openURL) private var openURL

    private var pins: Bool { field.pinsReceiver }
    private var count: Int { ModuleFormModel.codeCount(typed) }

    var body: some View {
        List {
            Section {
                codeRow
            } header: {
                header
            } footer: {
                footer
            }
            cameraSection
        }
        .listSectionSpacing(20)
        .scrollDismissesKeyboard(.interactively)
        .disabled(form.saving)
        .onAppear(perform: start)
        .onChange(of: typed) { _, now in typedChanged(now) }
        .toolbar { submitItem }
    }

    private var codeRow: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(verbatim: form.label(field))
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            HStack(spacing: 8) {
                input
                if pins { paste }
            }
            if let problem = form.problem {
                FieldNotes(error: Text(verbatim: problem.text), help: nil)
            }
        }
        .listRowInsets(EdgeInsets(top: 10, leading: 20, bottom: 10, trailing: 12))
        .contentShape(Rectangle())
        .onTapGesture { focus = field.key }
    }

    private var input: some View {
        let prompt = pins ? "XXXX XXXX XXXX XXXX" : String(localized: L.Forms.required)
        let transform: ((String) -> String)? = pins ? { ModuleFormModel.typedCode($0) } : nil
        return FormTextInput(text: $typed, focus: $focus, key: field.key, placeholder: prompt, style: style,
                             transform: transform, onReturn: { Task { await send() } })
            .accessibilityLabel(Text(verbatim: form.label(field)))
            .accessibilityIdentifier("field.\(field.key)")
    }

    private var paste: some View {
        PasteButton(payloadType: String.self) { strings in
            guard let text = strings.first else { return }
            Task { @MainActor in typed = ModuleFormModel.typedCode(text) }
        }
        .labelStyle(.iconOnly)
        .buttonBorderShape(.circle)
        .accessibilityIdentifier("scan.paste")
    }

    @ViewBuilder private var header: some View {
        if let description = form.formDescription {
            Text(verbatim: description)
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .textCase(nil)
                .readableLineLimit(2)
        }
    }

    @ViewBuilder private var footer: some View {
        if pins {
            Text(L.Forms.scanCount(count, ModuleFormModel.codeLength))
                .font(.footnote.monospacedDigit())
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("scan.count")
        }
    }

    @ViewBuilder private var cameraSection: some View {
        if ScanCamera.isUsable {
            Section {
                Button { form.scanMode = .camera } label: {
                    Label { Text(L.Forms.scanCamera) } icon: { Image(systemName: "qrcode.viewfinder") }
                        .font(.subheadline.weight(.semibold))
                }
                .accessibilityIdentifier("scan.camera")
            }
        } else if CameraAccess.current == .denied, FieldScan.isOffered {
            Section {
                Text(L.Tabs.fieldScanDenied).font(.footnote).foregroundStyle(.secondary)
                if let settings = URL(string: UIApplication.openSettingsURLString) {
                    Button { openURL(settings) } label: { Text(L.openSettings) }
                }
            }
        }
    }

    /// A code that is not a receiver's has no length to end on: it is sent with ✓.
    @ToolbarContentBuilder private var submitItem: some ToolbarContent {
        if !pins {
            FormSubmitItem(form: form) { Task { await send() } }
        }
    }

    private func start() {
        let value = form.values[field.key] ?? ""
        typed = pins ? ModuleFormModel.typedCode(value) : value
        focus = field.key
    }

    /// What is typed goes into the form (a receiver's code without its spaces); its 16th character sends it.
    private func typedChanged(_ now: String) {
        form.enter(pins ? ReceiverCode.normalized(now) : now, in: field)
        form.markTyped()
        if pins, ModuleFormModel.codeCount(now) == ModuleFormModel.codeLength, !form.saving {
            Task { await send() }
        }
    }

    private var style: FormTextInput.Style {
        FormTextInput.Style(contentType: nil, keyboard: .asciiCapable, capitals: pins ? .allCharacters : .none,
                            returnKey: .done, context: "form.\(form.moduleID).\(form.formID).\(field.key)",
                            font: .title3, monospaced: pins)
    }

    private func send() async {
        guard form.canSubmit else { return }
        await submit()
    }
}
