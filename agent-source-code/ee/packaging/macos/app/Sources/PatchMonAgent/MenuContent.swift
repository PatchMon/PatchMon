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
        ForEach(StatusSummary.connection(store.state, store.status, now: store.now), id: \.self) { Text($0) }
        if store.status?.enrolmentLocked == true {
            Text(EnrolPolicy.lockedMessage)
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
            if let docker = StatusSummary.docker(status.docker) { Text(docker) }
            if let tools = StatusSummary.macTools(status.macTools) {
                Text(tools.text)
                if let details = tools.details {
                    Button("Details…") { Alerts.show(tools.text, details) }
                }
            }
            if let appStore = StatusSummary.appStore(status.appStore) { Text(appStore) }
            if StatusSummary.showsAppStoreUpdates(status.appStore) {
                Button("Open App Store Updates…") { NSWorkspace.shared.open(StatusSummary.appStoreUpdatesURL) }
            }
            if let compliance = StatusSummary.compliance(status.compliance, now: store.now) { Text(compliance) }
            if status.rebootRequired == true { Text("Restart required") }
            if let error = status.lastError { Text("Last error: \(error.prefix(120))") }
        }
    }

    private func lastReport(_ date: Date?) -> String {
        guard let date else { return "never" }
        return StatusSummary.relative(date, now: store.now)
    }
}
