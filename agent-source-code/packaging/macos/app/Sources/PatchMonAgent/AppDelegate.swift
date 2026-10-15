import AppKit
import PatchMonAgentCore

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    let store = StatusStore()
    let loginItem = LoginItem()

    func applicationWillFinishLaunching(_ notification: Notification) {
        NSAppleEventManager.shared().setEventHandler(
            self,
            andSelector: #selector(handleGetURL(_:withReplyEvent:)),
            forEventClass: AEEventClass(kInternetEventClass),
            andEventID: AEEventID(kAEGetURL)
        )
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        store.start()
    }

    @objc private func handleGetURL(_ event: NSAppleEventDescriptor, withReplyEvent reply: NSAppleEventDescriptor) {
        guard let string = event.paramDescriptor(forKeyword: keyDirectObject)?.stringValue,
              let components = URLComponents(string: string),
              components.scheme?.lowercased() == AgentPaths.urlScheme,
              ["enrol", "enroll"].contains(components.host?.lowercased())
        else { return }
        showEnrolWindow(prefill: components.queryItems?.first(where: { $0.name == "code" })?.value)
    }

    func showEnrolWindow(prefill: String? = nil) {
        EnrolWindowController.shared.show(
            prefill: prefill,
            replacing: store.status?.enrolled == true,
            currentServer: store.status?.serverURL,
            lockNote: EnrolPolicy.lockNote(
                locked: store.status?.enrolmentLocked == true,
                enrolled: store.status?.enrolled == true
            )
        ) { [store] in
            Task { await store.refresh() }
        }
    }
}
