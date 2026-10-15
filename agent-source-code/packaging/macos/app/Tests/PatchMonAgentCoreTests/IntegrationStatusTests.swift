import Foundation
import Testing
@testable import PatchMonAgentCore

private let en = Locale(identifier: "en_GB")
private let now = Date(timeIntervalSince1970: 1_791_969_330)

private func status(_ json: String) throws -> AgentStatus {
    try #require(AgentStatus.decode(Data(json.utf8)))
}

@Suite struct IntegrationStatusTests {
    @Test func decodesAllBlocks() throws {
        let s = try status(#"""
        {"enrolled":true,
         "docker":{"available":true,"runtime":"orbstack","socket":"/var/run/docker.sock","containers":12,"images":30,"updates":2},
         "app_store":{"apps":11,"outdated":2,"auto_update":false,"lookup_enabled":true},
         "compliance":{"available":true,"last_scan_at":"2026-10-14T07:15:30Z","profile":"CIS Level 1","score":78.4,"passed":40,"failed":8,"warn":3}}
        """#)
        #expect(s.docker?.containers == 12)
        #expect(s.docker?.socket == "/var/run/docker.sock")
        #expect(s.appStore?.autoUpdate == false)
        #expect(s.compliance?.failed == 8)
        #expect(StatusSummary.docker(s.docker) == "Docker: 12 containers, 2 image updates (OrbStack)")
        #expect(StatusSummary.appStore(s.appStore) == "App Store: 11 apps, 2 updates, auto-update off")
        #expect(StatusSummary.compliance(s.compliance, now: now, locale: en) == "Compliance: CIS Level 1, 78% (3 warnings), 2 hours ago")
    }

    @Test func missingBlocksAreHidden() throws {
        let s = try status(#"{"enrolled":true,"connected":true}"#)
        #expect(s.docker == nil && s.appStore == nil && s.compliance == nil)
        #expect(StatusSummary.docker(s.docker) == nil)
        #expect(StatusSummary.appStore(s.appStore) == nil)
        #expect(StatusSummary.compliance(s.compliance, now: now) == nil)
    }

    @Test func malformedBlocksDoNotBreakTheRest() throws {
        let s = try status(#"{"hostname":"mac","docker":"yes","app_store":[1],"compliance":{"score":"high","available":true}}"#)
        #expect(s.hostname == "mac")
        #expect(s.docker == nil)
        #expect(s.appStore == nil)
        #expect(s.compliance?.score == nil)
    }

    @Test func unavailableBlocksAreHidden() throws {
        let s = try status(#"{"docker":{"available":false},"compliance":{"available":false}}"#)
        #expect(StatusSummary.docker(s.docker) == nil)
        #expect(StatusSummary.compliance(s.compliance, now: now) == nil)
    }

    @Test func compactVariants() throws {
        let s = try status(#"""
        {"docker":{"available":true,"containers":1,"updates":0},
         "app_store":{"apps":1,"outdated":0,"auto_update":true,"lookup_enabled":true},
         "compliance":{"available":true,"profile":"CIS Level 2"}}
        """#)
        #expect(StatusSummary.docker(s.docker) == "Docker: 1 container")
        #expect(StatusSummary.appStore(s.appStore) == "App Store: 1 app, up to date")
        #expect(StatusSummary.compliance(s.compliance, now: now) == "Compliance: CIS Level 2, not scanned yet")
    }

    @Test func decodesEnrolmentLock() throws {
        #expect(try status(#"{"enrolment_locked":true}"#).enrolmentLocked == true)
        #expect(try status(#"{"enrolment_locked":false}"#).enrolmentLocked == false)
        #expect(try status(#"{"enrolled":true}"#).enrolmentLocked == nil)
        #expect(try status(#"{"enrolment_locked":"yes","hostname":"h"}"#).enrolmentLocked == nil)
    }

    @Test func lockShowsNoteButLeavesDecisionToAgent() throws {
        #expect(EnrolPolicy.lockNote(locked: true, enrolled: true) == EnrolPolicy.reEnrolLockedNote)
        #expect(EnrolPolicy.lockNote(locked: true, enrolled: false) == EnrolPolicy.lockedMessage)
        #expect(EnrolPolicy.lockNote(locked: false, enrolled: true) == nil)
        let decoded = Result<EnrolmentCode, EnrolmentCode.DecodeError>.success(
            try EnrolmentCode.decode(Data(#"{"url":"https://a.b","token":"t"}"#.utf8).base64EncodedString())
        )
        #expect(EnrolPolicy.canEnrol(decoded, origin: .typed, insecureConfirmed: false, replacing: true, replaceConfirmed: true, isRunning: false))
    }

    @Test func agentLockRefusalIsShownVerbatim() {
        let message = "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it. (the profile allows enrolment only with https://pm.example.com)"
        #expect(!EnrolPolicy.isAlreadyEnrolledError(message))
        let result = ProcessResult(status: 1, stdout: "", stderr: "0:211: execution error: \(message) (1)\n")
        #expect(AdminScriptOutcome(result) == .failed(message))
    }

    @Test func lockErrorIsShownVerbatimNotTreatedAsReEnrol() {
        let message = "enrolment is locked by your organisation's configuration profile; this Mac is already enrolled"
        #expect(!EnrolPolicy.isAlreadyEnrolledError(message))
        let result = ProcessResult(status: 1, stdout: "", stderr: "0:120: execution error: \(message) (1)\n")
        #expect(AdminScriptOutcome(result) == .failed(message))
    }

    @Test func agentShapeWhenEverythingIsOff() throws {
        let s = try status(#"""
        {"enrolment_locked":false,
         "docker":{"available":false,"runtime":"","socket":"","containers":0,"images":0,"updates":0},
         "app_store":{"apps":0,"outdated":0,"auto_update":null,"lookup_enabled":false},
         "compliance":{"available":false,"last_scan_at":null,"profile":"","score":0,"passed":0,"failed":0,"warn":0}}
        """#)
        #expect(s.appStore?.autoUpdate == nil)
        #expect(s.compliance?.profile == nil)
        #expect(StatusSummary.docker(s.docker) == nil)
        #expect(StatusSummary.appStore(s.appStore) == nil)
        #expect(StatusSummary.compliance(s.compliance, now: now) == nil)
    }

    @Test func mapsRuntimeIDs() {
        #expect(StatusSummary.runtimeName("docker-desktop") == "Docker Desktop")
        #expect(StatusSummary.runtimeName("orbstack") == "OrbStack")
        #expect(StatusSummary.runtimeName("colima") == "Colima")
        #expect(StatusSummary.runtimeName("rancher") == "Rancher Desktop")
        #expect(StatusSummary.runtimeName("other") == nil)
        #expect(StatusSummary.runtimeName(nil) == nil)
        #expect(StatusSummary.runtimeName("podman") == "podman")
    }

    @Test func shortensMappedProfileForMenu() throws {
        #expect(StatusSummary.shortProfile("CIS Level 1 (via NIST mSCP mapping)") == "CIS Level 1")
        #expect(StatusSummary.shortProfile("CIS Level 1") == "CIS Level 1")
        let s = try status(#"{"compliance":{"available":true,"last_scan_at":"2026-10-14T07:15:30Z","profile":"CIS Level 1 (via NIST mSCP mapping)","score":78,"warn":0}}"#)
        #expect(StatusSummary.compliance(s.compliance, now: now, locale: en) == "Compliance: CIS Level 1, 78%, 2 hours ago")
    }

    @Test(arguments: [
        (#"{"requested":true,"homebrew":"installing","mas":"missing"}"#, "Setting up Homebrew and mas…"),
        (#"{"requested":true,"homebrew":"installed","mas":"installing"}"#, "Setting up mas…"),
        (#"{"requested":true,"homebrew":"failed","mas":"installing","last_error":"curl: (6) could not resolve host"}"#, "Homebrew install failed"),
        (#"{"requested":true,"homebrew":"failed","mas":"failed"}"#, "Homebrew and mas install failed"),
    ])
    func macToolsLine(json: String, expected: String) throws {
        let line = try #require(StatusSummary.macTools(try status(#"{"mac_tools":"# + json + "}").macTools))
        #expect(line.text == expected)
    }

    @Test func macToolsDetailsOnlyOnFailure() throws {
        let failed = try status(#"{"mac_tools":{"requested":true,"homebrew":"failed","mas":"installed","last_error":"boom"}}"#)
        #expect(StatusSummary.macTools(failed.macTools)?.details == "boom")
        let installing = try status(#"{"mac_tools":{"requested":true,"homebrew":"installing","mas":"installed","last_error":"old"}}"#)
        #expect(StatusSummary.macTools(installing.macTools)?.details == nil)
    }

    @Test func macToolsHiddenWhenDoneOrNotRequested() throws {
        #expect(StatusSummary.macTools(try status(#"{"mac_tools":{"requested":true,"homebrew":"installed","mas":"installed"}}"#).macTools) == nil)
        #expect(StatusSummary.macTools(try status(#"{"mac_tools":{"requested":false,"homebrew":"missing","mas":"missing"}}"#).macTools) == nil)
        #expect(StatusSummary.macTools(try status(#"{"enrolled":true}"#).macTools) == nil)
        let odd = try status(#"{"hostname":"h","mac_tools":{"requested":true,"homebrew":"exploded","mas":7}}"#)
        #expect(odd.hostname == "h")
        #expect(odd.macTools?.homebrew == nil)
        #expect(StatusSummary.macTools(odd.macTools) == nil)
    }

    @Test func appStoreUpdatesItemVisibility() throws {
        #expect(StatusSummary.showsAppStoreUpdates(try status(#"{"app_store":{"apps":11,"outdated":2,"lookup_enabled":true}}"#).appStore))
        #expect(StatusSummary.showsAppStoreUpdates(try status(#"{"app_store":{"apps":11,"outdated":1}}"#).appStore))
        #expect(!StatusSummary.showsAppStoreUpdates(try status(#"{"app_store":{"apps":11,"outdated":0,"lookup_enabled":true}}"#).appStore))
        #expect(!StatusSummary.showsAppStoreUpdates(try status(#"{"app_store":{"apps":11,"outdated":3,"lookup_enabled":false}}"#).appStore))
        #expect(!StatusSummary.showsAppStoreUpdates(try status(#"{"app_store":{"apps":11}}"#).appStore))
        #expect(!StatusSummary.showsAppStoreUpdates(try status(#"{"enrolled":true}"#).appStore))
        #expect(StatusSummary.appStoreUpdatesURL.absoluteString == "macappstore://showUpdatesPage")
    }

    @Test func appStoreWithoutLookupOmitsUpdates() throws {
        let s = try status(#"{"app_store":{"apps":5,"outdated":0,"lookup_enabled":false}}"#)
        #expect(StatusSummary.appStore(s.appStore) == "App Store: 5 apps")
    }
}
