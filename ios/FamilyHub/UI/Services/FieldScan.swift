import AVFoundation
import HubKit
import SwiftUI
import VisionKit

// A form's text field with `scan: qr` (docs/CONTRACT.md "Pairing a receiver"): a camera button in the field's box opens
// VisionKit's QR scanner, and the scanned text goes into the field unchanged. The button shows only where the camera
// can scan (never on the simulator); the person can always type instead.

enum FieldScan {
    /// The camera can scan here: VisionKit's scanner is supported, and the camera is allowed or not asked yet (a
    /// denied camera is explained in the sheet, with the way to Settings). DEBUG: `-fakeScan <text>` always offers it.
    @MainActor static var isOffered: Bool {
        if fakeText != nil { return true }
        guard DataScannerViewController.isSupported else { return false }
        switch CameraAccess.current {
        case .restricted, .unavailable: return false
        case .allowed: return DataScannerViewController.isAvailable
        case .notDetermined, .denied: return true
        }
    }

    /// DEBUG `-fakeScan <text>`: the button puts this text into the field, as a scan would (UI tests, the simulator).
    static var fakeText: String? {
        #if DEBUG
        UserDefaults.standard.string(forKey: "fakeScan")
        #else
        nil
        #endif
    }
}

/// The camera button inside a field's box.
struct FieldScanButton: View {
    let key: String
    @Binding var value: String
    @State private var scanning = false

    var body: some View {
        Button {
            if let fake = FieldScan.fakeText {
                value = fake
            } else {
                scanning = true
            }
        } label: {
            Image(systemName: "qrcode.viewfinder")
        }
        .buttonStyle(.borderless)
        .foregroundStyle(Color.accentColor)
        .accessibilityLabel(Text(L.scanTitle))
        .accessibilityIdentifier("field.\(key).scan")
        .sheet(isPresented: $scanning) {
            FieldScanSheet { code in
                value = code
                scanning = false
            }
        }
    }
}

/// The camera sheet of a field: the first QR code read fills the field and closes it.
struct FieldScanSheet: View {
    let onCode: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var access = CameraAccess.current
    @State private var recognized = 0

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
            guard DataScannerViewController.isSupported else {
                access = .unavailable
                return
            }
            if access == .notDetermined {
                access = await AVCaptureDevice.requestAccess(for: .video) ? .allowed : .denied
            }
        }
        .sensoryFeedback(.success, trigger: recognized)
    }

    @ViewBuilder private var content: some View {
        switch access {
        case .allowed where DataScannerViewController.isSupported && DataScannerViewController.isAvailable:
            ZStack(alignment: .bottom) {
                QRScannerView { code in
                    recognized += 1
                    onCode(code)
                }
                .ignoresSafeArea(edges: .bottom)
                Text(L.Tabs.fieldScanHint)
                    .font(.callout)
                    .multilineTextAlignment(.center)
                    .padding(16)
                    .glassEffect(.regular, in: .rect(cornerRadius: 20))
                    .padding(20)
            }
        case .notDetermined:
            ProgressView()
        default:
            ContentUnavailableView {
                Label { Text(L.cameraDeniedTitle) } icon: { Image(systemName: "camera.fill") }
            } description: {
                Text(L.Tabs.fieldScanDenied)
            } actions: {
                if access == .denied, let settings = URL(string: UIApplication.openSettingsURLString) {
                    Button { openURL(settings) } label: { Text(L.openSettings).onAccent() }
                        .accentFilledButton()
                }
            }
        }
    }
}
