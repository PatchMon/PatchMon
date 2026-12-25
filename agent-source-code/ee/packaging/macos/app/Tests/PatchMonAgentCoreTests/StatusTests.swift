import Foundation
import Testing
@testable import PatchMonAgentCore

@Suite struct StatusTests {
    @Test func decodesFullStatus() throws {
        let json = #"""
        {"version":"2.1.0","server_url":"https://pm.example.com","hostname":"mac-1","enrolled":true,"connected":true,
         "last_report_at":"2026-10-14T09:15:30.123456789Z","last_error":"","package_counts":{"total":120,"outdated":7,"security":2},
         "reboot_required":true}
        """#
        let status = try #require(AgentStatus.decode(Data(json.utf8)))
        #expect(status.version == "2.1.0")
        #expect(status.packageCounts?.outdated == 7)
        #expect(status.lastError == nil)
        #expect(status.rebootRequired == true)
        #expect(status.lastReportAt?.timeIntervalSince1970.rounded() == 1_791_969_330)
    }

    @Test func toleratesPartialAndMistypedFields() throws {
        let status = try #require(AgentStatus.decode(Data(#"{"enrolled":"yes","hostname":"h","last_report_at":null}"#.utf8)))
        #expect(status.enrolled == nil)
        #expect(status.hostname == "h")
        #expect(status.lastReportAt == nil)
    }

    @Test func treatsBlankStringsAsMissing() throws {
        let status = try #require(AgentStatus.decode(Data(#"{"hostname":"","version":"  ","server_url":"https://a.b","last_error":""}"#.utf8)))
        #expect(status.hostname == nil)
        #expect(status.version == nil)
        #expect(status.lastError == nil)
        #expect(status.serverURL == "https://a.b")
    }

    @Test func logFileMustBeAbsolute() throws {
        let absolute = try #require(AgentStatus.decode(Data(#"{"log_file":"/var/log/patchmon/agent.log"}"#.utf8)))
        #expect(absolute.logFile == "/var/log/patchmon/agent.log")
        #expect(AgentPaths.logCandidates(statusLogFile: absolute.logFile) == ["/var/log/patchmon/agent.log", AgentPaths.logFile])
        let relative = try #require(AgentStatus.decode(Data(#"{"log_file":"agent.log"}"#.utf8)))
        #expect(relative.logFile == nil)
        #expect(AgentPaths.logCandidates(statusLogFile: relative.logFile) == [AgentPaths.logFile])
    }

    @Test func badgeFollowsState() {
        #expect(AgentState.connected.badge == .none)
        #expect(AgentState.notEnrolled.badge == .attention)
        #expect(AgentState.disconnected.badge == .attention)
        #expect(AgentState.notRunning.badge == .off)
        #expect(AgentState.notInstalled.badge == .off)
    }

    @Test func rejectsTruncatedFile() {
        #expect(AgentStatus.decode(Data(#"{"enrolled":tr"#.utf8)) == nil)
        #expect(AgentStatus.decode(Data()) == nil)
    }

    @Test(arguments: ["2026-10-14T09:15:30Z", "2026-10-14T09:15:30.5Z", "2026-10-14T10:15:30.123456+01:00"])
    func parsesRFC3339Variants(value: String) {
        #expect(AgentStatus.parseDate(value) != nil)
    }

    @Test func derivesState() throws {
        let connected = try #require(AgentStatus.decode(Data(#"{"enrolled":true,"connected":true}"#.utf8)))
        let offline = try #require(AgentStatus.decode(Data(#"{"enrolled":true,"connected":false}"#.utf8)))
        #expect(AgentState(status: nil, daemonLoaded: false, binaryInstalled: false) == .notInstalled)
        #expect(AgentState(status: nil, daemonLoaded: false, binaryInstalled: true) == .notEnrolled)
        #expect(AgentState(status: connected, daemonLoaded: false, binaryInstalled: true) == .notRunning)
        #expect(AgentState(status: nil, daemonLoaded: true, binaryInstalled: true) == .notEnrolled)
        #expect(AgentState(status: connected, daemonLoaded: true, binaryInstalled: true) == .connected)
        #expect(AgentState(status: offline, daemonLoaded: true, binaryInstalled: true) == .disconnected)
    }

    @Test func cleansOsascriptErrors() {
        let failed = ProcessResult(status: 1, stdout: "", stderr: "0:142: execution error: enroll: bootstrap token expired (1)\n")
        #expect(AdminScriptOutcome(failed) == .failed("enroll: bootstrap token expired"))
        let cancelled = ProcessResult(status: 1, stdout: "", stderr: "0:58: execution error: User canceled. (-128)\n")
        #expect(AdminScriptOutcome(cancelled) == .cancelled)
        #expect(AdminScriptOutcome(ProcessResult(status: 0, stdout: "", stderr: "")) == .succeeded)
    }
}
