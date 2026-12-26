import Foundation
import Testing
@testable import PatchMonAgentCore

private func status(_ json: String) throws -> AgentStatus {
    try #require(AgentStatus.decode(Data(json.utf8)))
}

private func state(_ status: AgentStatus?, stale: Bool = false, loaded: Bool = true) -> AgentState {
    AgentState(status: status, daemonLoaded: loaded, binaryInstalled: true, heartbeatStale: stale)
}

@Suite struct ConnectionTests {
    let now = Date(timeIntervalSince1970: 1_798_290_000)

    @Test func oldStatusFileIsNeverConnected() throws {
        let connected = try status(#"{"enrolled":true,"connected":true,"updated_at":"2026-12-26T13:00:00Z"}"#)
        #expect(state(connected) == .connected)
        #expect(state(connected, stale: true) == .notResponding)
        #expect(state(connected, stale: true, loaded: false) == .notRunning)
        #expect(AgentState.notResponding.badge == .off)
    }

    @Test func connectingOnlyBeforeTheFirstFailure() throws {
        #expect(state(try status(#"{"enrolled":true,"connected":false,"updated_at":"2026-12-26T13:00:00Z"}"#)) == .connecting)
        #expect(state(try status(#"{"enrolled":true,"connected":false,"updated_at":"2026-12-26T13:00:00Z","connection_error":"x"}"#)) == .disconnected)
        #expect(state(try status(#"{"enrolled":true,"connected":false}"#)) == .disconnected)
    }

    private func staleness(_ polls: [(beat: Double?, now: Double, awake: Double)]) -> [Bool] {
        var monitor = HeartbeatMonitor()
        let start = SuspendingClock.now
        return polls.map { poll in
            monitor.isStale(beat: poll.beat.map { now + $0 }, now: now + poll.now, clock: start.advanced(by: .seconds(poll.awake)))
        }
    }

    @Test func heartbeatGoesStaleAfterTheLimit() {
        #expect(staleness([(0, 0, 0), (0, 60, 60), (0, 61, 61), (61, 62, 62)]) == [false, false, true, false])
    }

    @Test func sleepDoesNotMakeTheHeartbeatStale() {
        #expect(staleness([(0, 0, 0), (0, 28800, 10), (28805, 28810, 20)]) == [false, false, false])
    }

    @Test func fileThatIsOldWhenTheAppStartsStaysStale() {
        #expect(staleness([(-3600, 0, 0), (-3600, 10, 10), (11, 12, 12)]) == [true, true, false])
    }

    @Test func agentsWithoutAHeartbeatAreNotStale() {
        #expect(staleness([(nil, 0, 0), (nil, 3600, 3600)]) == [false, false])
    }

    @Test func saysSinceWhenAndWhy() throws {
        let down = try status(#"""
        {"enrolled":true,"connected":false,"updated_at":"2026-12-26T13:00:00Z","disconnected_since":"2026-12-26T12:55:00Z",
         "connection_error":"The server does not answer"}
        """#)
        let at = try #require(AgentStatus.parseDate("2026-12-26T13:00:00Z"))
        let lines = StatusSummary.connection(
            .disconnected, down, now: at, locale: Locale(identifier: "en_GB"), timeZone: try #require(TimeZone(identifier: "UTC"))
        )
        #expect(lines.count == 2)
        #expect(lines.first?.hasPrefix("Since: 26 Dec 2026") == true)
        #expect(lines.first?.contains("12:55") == true)
        #expect(lines.first?.hasSuffix("(5 minutes ago)") == true)
        #expect(lines.last == "Reason: The server does not answer")
        #expect(StatusSummary.connection(.connected, down, now: at).isEmpty)
    }
}
