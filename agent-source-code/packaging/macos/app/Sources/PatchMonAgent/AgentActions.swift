import AppKit
import PatchMonAgentCore

@MainActor
enum AgentActions {
    static func openServer(_ url: URL) {
        NSWorkspace.shared.open(url)
    }

    static func viewLogs(_ path: String) {
        guard FileManager.default.isReadableFile(atPath: path) else {
            Alerts.show(
                "The agent log needs administrator access",
                "\(path) is readable only by root. View it in Terminal with:\n\nsudo less \(path)"
            )
            return
        }
        let log = URL(fileURLWithPath: path)
        guard let console = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.apple.Console") else {
            NSWorkspace.shared.open(log)
            return
        }
        NSWorkspace.shared.open([log], withApplicationAt: console, configuration: NSWorkspace.OpenConfiguration())
    }

    static func restartAgent(then refresh: @escaping @MainActor () async -> Void) {
        Task {
            do {
                let result = try await ProcessRunner.runAdminShell(try PrivilegedCommand.restart())
                if case .failed(let message) = AdminScriptOutcome(result) {
                    Alerts.show("Could not restart the agent", message)
                }
            } catch {
                Alerts.show("Could not restart the agent", error.localizedDescription)
            }
            await refresh()
        }
    }

    static func showAbout() {
        NSApp.activate(ignoringOtherApps: true)
        NSApp.orderFrontStandardAboutPanel(options: [
            .credits: NSAttributedString(string: "Menu-bar companion for the PatchMon agent."),
        ])
    }
}
