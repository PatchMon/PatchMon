import AppKit
import SwiftUI

@MainActor
final class EnrolWindowController {
    static let shared = EnrolWindowController()

    private let model = EnrolModel()
    private var window: NSWindow?

    func show(prefill: String?, replacing: Bool, currentServer: String?, lockNote: String?, onFinished: @escaping @MainActor () -> Void) {
        model.onFinished = onFinished
        if window?.isVisible != true {
            model.clearIfIdle()
        }
        model.setReplacing(replacing, currentServer: currentServer)
        model.lockNote = lockNote
        if let prefill {
            model.receiveLink(prefill)
        }
        let window = window ?? makeWindow()
        self.window = window
        NSApp.activate(ignoringOtherApps: true)
        window.center()
        window.makeKeyAndOrderFront(nil)
    }

    private func makeWindow() -> NSWindow {
        let host = NSHostingController(rootView: EnrolView(model: model) { [weak self] in self?.close() })
        let window = NSWindow(contentViewController: host)
        window.title = "Enrol this Mac"
        window.styleMask = [.titled, .closable]
        window.isReleasedWhenClosed = false
        return window
    }

    private func close() {
        window?.close()
    }
}
