import AppKit
import PatchMonAgentCore
import SwiftUI

struct MenuContent: View {
    @ObservedObject var store: StatusStore
    @ObservedObject var loginItem: LoginItem
    let onEnrol: () -> Void

    var body: some View {
        Text(store.state.title)
        if store.state == .notInstalled {
            Text("Install PatchMonAgent.pkg first")
        }
        details
        Divider()
        Button(store.status?.enrolled == true ? "Re-enrol…" : "Enrol this Mac…") {
            onEnrol()
        }
        .disabled(!store.state.canEnrol)
        Button("Open PatchMon") {
            if let url = store.serverURL { AgentActions.openServer(url) }
        }
        .disabled(store.serverURL == nil)
        Button("View Logs") {
            if let path = store.logPath { AgentActions.viewLogs(path) }
        }
        .disabled(store.logPath == nil)
        Button("Restart Agent") {
            AgentActions.restartAgent { await store.refresh() }
        }
        .disabled(store.state == .notInstalled)
        Divider()
        Toggle("Launch at Login", isOn: Binding(get: { loginItem.isEnabled }, set: { loginItem.set($0) }))
        Button("About PatchMon Agent") { AgentActions.showAbout() }
        Button("Quit PatchMon Agent") { NSApp.terminate(nil) }
            .keyboardShortcut("q")
    }

    @ViewBuilder
    private var details: some View {
        if let status = store.status {
            if let server = status.serverURL { Text("Server: \(server)") }
            if let hostname = status.hostname { Text("Host: \(hostname)") }
            if let version = status.version { Text("Agent: \(version)") }
            Text("Last report: \(lastReport(status.lastReportAt))")
            if let counts = status.packageCounts {
                Text("Updates: \(counts.outdated ?? 0) outdated, \(counts.security ?? 0) security")
            }
            if status.rebootRequired == true { Text("Restart required") }
            if let error = status.lastError { Text("Last error: \(error.prefix(120))") }
        }
    }

    private func lastReport(_ date: Date?) -> String {
        guard let date else { return "never" }
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter.localizedString(for: min(date, store.now), relativeTo: store.now)
    }
}
