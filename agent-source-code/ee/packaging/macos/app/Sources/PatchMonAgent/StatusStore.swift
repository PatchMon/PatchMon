import Foundation
import PatchMonAgentCore

struct StatusSnapshot: Sendable {
    let status: AgentStatus?
    let daemonLoaded: Bool
    let binaryInstalled: Bool
    let logPath: String?

    @concurrent
    static func probe() async -> StatusSnapshot {
        let data = FileManager.default.contents(atPath: AgentPaths.statusFile)
        let launchctl = try? await ProcessRunner.run("/bin/launchctl", ["print", AgentPaths.daemonTarget])
        let status = data.flatMap(AgentStatus.decode)
        return StatusSnapshot(
            status: status,
            daemonLoaded: launchctl?.status == 0,
            binaryInstalled: FileManager.default.isExecutableFile(atPath: AgentPaths.binary),
            logPath: AgentPaths.logCandidates(statusLogFile: status?.logFile)
                .first(where: FileManager.default.fileExists(atPath:))
        )
    }
}

@MainActor
final class StatusStore: ObservableObject {
    @Published private(set) var status: AgentStatus?
    @Published private(set) var state: AgentState = .notInstalled
    @Published private(set) var now = Date()
    @Published private(set) var logPath: String?

    private var pollTask: Task<Void, Never>?
    private var heartbeat = HeartbeatMonitor()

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
        now = Date()
        status = snapshot.status
        state = AgentState(
            status: snapshot.status,
            daemonLoaded: snapshot.daemonLoaded,
            binaryInstalled: snapshot.binaryInstalled,
            heartbeatStale: heartbeat.isStale(beat: snapshot.status?.updatedAt, now: now, clock: .now)
        )
        logPath = snapshot.logPath
    }

    var serverURL: URL? {
        status?.serverURL.flatMap { try? EnrolmentCode.validateServerURL($0) }
    }
}
