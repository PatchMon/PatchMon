import Foundation
import PatchMonAgentCore

struct StatusSnapshot: Sendable {
    let status: AgentStatus?
    let daemonLoaded: Bool
    let binaryInstalled: Bool
    let logExists: Bool

    @concurrent
    static func probe() async -> StatusSnapshot {
        let data = FileManager.default.contents(atPath: AgentPaths.statusFile)
        let launchctl = try? await ProcessRunner.run("/bin/launchctl", ["print", AgentPaths.daemonTarget])
        return StatusSnapshot(
            status: data.flatMap(AgentStatus.decode),
            daemonLoaded: launchctl?.status == 0,
            binaryInstalled: FileManager.default.isExecutableFile(atPath: AgentPaths.binary),
            logExists: FileManager.default.fileExists(atPath: AgentPaths.logFile)
        )
    }
}

@MainActor
final class StatusStore: ObservableObject {
    @Published private(set) var status: AgentStatus?
    @Published private(set) var state: AgentState = .notInstalled
    @Published private(set) var now = Date()
    @Published private(set) var logExists = false

    private var pollTask: Task<Void, Never>?

    func start() {
        guard pollTask == nil else { return }
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                await self?.refresh()
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }

    func refresh() async {
        let snapshot = await StatusSnapshot.probe()
        status = snapshot.status
        state = AgentState(status: snapshot.status, daemonLoaded: snapshot.daemonLoaded, binaryInstalled: snapshot.binaryInstalled)
        logExists = snapshot.logExists
        now = Date()
    }

    var serverURL: URL? {
        status?.serverURL.flatMap { try? EnrolmentCode.validateServerURL($0) }
    }
}
