import SwiftUI

@main
struct PatchMonAgentApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate

    var body: some Scene {
        MenuBarExtra {
            MenuContent(store: appDelegate.store, loginItem: appDelegate.loginItem) {
                appDelegate.showEnrolWindow()
            }
        } label: {
            MenuBarLabel(store: appDelegate.store)
        }
        .menuBarExtraStyle(.menu)
    }
}

struct MenuBarLabel: View {
    @ObservedObject var store: StatusStore

    var body: some View {
        Image(systemName: store.state.symbolName)
            .accessibilityLabel("PatchMon Agent: \(store.state.title)")
    }
}
