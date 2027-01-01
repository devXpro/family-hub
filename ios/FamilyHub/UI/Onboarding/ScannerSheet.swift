import AVFoundation
import HubKit
import SwiftUI
import VisionKit

/// O2: the camera reads a hub's QR code (VisionKit's data scanner, QR only). A hub link closes the sheet and opens
/// the link's flow; a setup link offers Safari; anything else says so and the camera keeps reading.
struct ScannerSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var access = CameraAccess.current
    @State private var note: Note?
    @State private var recognized = 0

    enum Note: Equatable {
        case notHub
        case setup(URL)
    }

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(Text(L.scanTitle))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(role: .cancel) { dismiss() } label: { Text(L.cancel) }
                    }
                }
        }
        .task {
            if access == .notDetermined {
                access = await AVCaptureDevice.requestAccess(for: .video) ? .allowed : .denied
            }
        }
        .sensoryFeedback(.success, trigger: recognized)
    }

    @ViewBuilder private var content: some View {
        switch access {
        case .allowed where DataScannerViewController.isAvailable, .notDetermined:
            ZStack(alignment: .bottom) {
                QRCameraView(isAllowed: access == .allowed, onCode: read)
                    .ignoresSafeArea(edges: .bottom)
                VStack(spacing: 12) {
                    noteView
                    Text(L.scanHint)
                        .font(.callout)
                        .multilineTextAlignment(.center)
                }
                .padding(16)
                .glassEffect(.regular, in: .rect(cornerRadius: 20))
                .padding(20)
            }
        default:
            ContentUnavailableView {
                Label { Text(L.cameraDeniedTitle) } icon: { Image(systemName: "camera.fill") }
            } description: {
                Text(L.cameraDeniedText)
            } actions: {
                if access == .denied, let settings = URL(string: UIApplication.openSettingsURLString) {
                    Button { openURL(settings) } label: { Text(L.openSettings).onAccent() }
                        .accentFilledButton()
                }
            }
        }
    }

    @ViewBuilder private var noteView: some View {
        switch note {
        case .notHub:
            Label { Text(L.scanNotHub) } icon: { Image(systemName: "exclamationmark.triangle.fill") }
                .font(.callout.weight(.semibold))
                .foregroundStyle(Color.warningText)
        case .setup(let url):
            VStack(spacing: 8) {
                Text(L.setupTitle).font(.headline)
                Text(L.setupText).font(.callout).multilineTextAlignment(.center)
                Button { openURL(url) } label: { Text(L.openSafari).onAccent() }
                    .accentFilledButton()
            }
        case nil:
            EmptyView()
        }
    }

    private func read(_ payload: String) {
        switch LinkInput.read(payload, appScheme: model.env.appScheme, expected: nil) {
        case .link(let link):
            recognized += 1
            dismiss()
            model.open(link, pastedChangeCount: nil)
        case .setup(let url):
            note = .setup(url)
        case .notLink, .otherHub:
            note = .notHub
        }
    }
}

/// Whether the app may use the camera.
enum CameraAccess: Equatable {
    case allowed, denied, restricted, notDetermined
    /// No camera that can scan: the same words without the Settings button.
    case unavailable

    @MainActor static var current: CameraAccess {
        // A device without a camera scanner (the simulator) is not asked for the camera at all.
        guard DataScannerViewController.isSupported else { return .unavailable }
        return switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: .allowed
        case .notDetermined: .notDetermined
        case .restricted: .restricted
        default: .denied
        }
    }
}

/// The camera of a scanning sheet: black, as the camera is before its first picture, until the person allowed it.
struct QRCameraView: View {
    let isAllowed: Bool
    let onCode: (String) -> Void

    var body: some View {
        ZStack {
            Color.black
            if isAllowed { QRScannerView(onCode: onCode) }
        }
    }
}

/// VisionKit's scanner, QR codes only (also a form field's, `FieldScanSheet`).
struct QRScannerView: UIViewControllerRepresentable {
    /// VisionKit's own outline around a code it sees (off where the screen draws its own guide).
    var highlights = true
    let onCode: (String) -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let scanner = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])],
                                                qualityLevel: .balanced, recognizesMultipleItems: false,
                                                isHighFrameRateTrackingEnabled: false, isHighlightingEnabled: highlights)
        scanner.delegate = context.coordinator
        try? scanner.startScanning()
        return scanner
    }

    func updateUIViewController(_ controller: DataScannerViewController, context: Context) {
        context.coordinator.onCode = onCode
    }

    static func dismantleUIViewController(_ controller: DataScannerViewController, coordinator: Coordinator) {
        controller.stopScanning()
    }

    func makeCoordinator() -> Coordinator { Coordinator(onCode: onCode) }

    @MainActor
    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        var onCode: (String) -> Void
        private var last: String?

        init(onCode: @escaping (String) -> Void) {
            self.onCode = onCode
        }

        func dataScanner(_ dataScanner: DataScannerViewController, didAdd addedItems: [RecognizedItem],
                         allItems: [RecognizedItem]) {
            for item in addedItems {
                guard case .barcode(let code) = item, let payload = code.payloadStringValue, payload != last else {
                    continue
                }
                last = payload
                onCode(payload)
            }
        }
    }
}
