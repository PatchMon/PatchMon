import Foundation
import Testing
@testable import PatchMonAgentCore

@Suite struct PrivilegedCommandTests {
    @Test func enrolCommandWithServiceInstall() throws {
        let command = try PrivilegedCommand.enrol(
            serverURL: "https://pm.example.com",
            skipSSLVerify: true,
            tokenFile: "/tmp/x/token",
            installService: true
        )
        #expect(command == "'/usr/local/libexec/patchmon/patchmon-agent' 'enroll' '--url' 'https://pm.example.com' '--bootstrap-token-stdin' '--skip-ssl-verify' < '/tmp/x/token' && '/usr/local/libexec/patchmon/patchmon-agent' 'service' 'install'")
    }

    @Test func enrolCommandWithoutServiceInstall() throws {
        let command = try PrivilegedCommand.enrol(serverURL: "http://a.b", skipSSLVerify: false, tokenFile: "/t", installService: false)
        #expect(command == "'/usr/local/libexec/patchmon/patchmon-agent' 'enroll' '--url' 'http://a.b' '--bootstrap-token-stdin' < '/t'")
    }

    @Test func enrolCommandPassesTokenOnlyViaStdin() async throws {
        let file = try SecretFile.create(contents: "s3cr3t-token")
        defer { file.remove() }
        let fake = try fakeBinary()
        defer { try? FileManager.default.removeItem(atPath: fake) }
        let command = try PrivilegedCommand.enrol(
            serverURL: "https://evil.example/'; touch /tmp/pwned; '",
            skipSSLVerify: false,
            tokenFile: file.path,
            installService: false,
            binary: fake
        )
        #expect(!command.contains("s3cr3t-token"))
        let result = try await ProcessRunner.run("/bin/sh", ["-c", command])
        #expect(result.status == 0, "\(result.stderr)")
        #expect(result.stdout == "enroll|--url|https://evil.example/'; touch /tmp/pwned; '|--bootstrap-token-stdin|stdin=s3cr3t-token\n")
    }

    @Test func reEnrolCommandPassesForce() throws {
        let command = try PrivilegedCommand.enrol(serverURL: "https://a.b", skipSSLVerify: true, tokenFile: "/t", installService: false, force: true)
        #expect(command == "'/usr/local/libexec/patchmon/patchmon-agent' 'enroll' '--url' 'https://a.b' '--bootstrap-token-stdin' '--skip-ssl-verify' '--force' < '/t'")
    }

    @Test(arguments: [
        (#"{"url":"https://a.b","token":"s3cr3t-token","mac_tools":true}"#, false, "|--install-mac-tools"),
        (#"{"url":"https://a.b","token":"s3cr3t-token","mac_tools":true,"skip_ssl_verify":true}"#, true, "|--skip-ssl-verify|--install-mac-tools|--force"),
        (#"{"url":"https://a.b","token":"s3cr3t-token","mac_tools":false}"#, false, ""),
        (#"{"url":"https://a.b","token":"s3cr3t-token"}"#, false, ""),
    ])
    func enrolFromCodePassesInstallHomebrew(json: String, force: Bool, flags: String) async throws {
        let code = try EnrolmentCode.decode(Data(json.utf8).base64EncodedString())
        let file = try SecretFile.create(contents: code.token)
        defer { file.remove() }
        let fake = try fakeBinary()
        defer { try? FileManager.default.removeItem(atPath: fake) }
        let command = try PrivilegedCommand.enrol(code: code, tokenFile: file.path, installService: false, force: force, binary: fake)
        #expect(!command.contains("s3cr3t-token"))
        let result = try await ProcessRunner.run("/bin/sh", ["-c", command])
        #expect(result.stdout == "enroll|--url|https://a.b|--bootstrap-token-stdin\(flags)|stdin=s3cr3t-token\n")
    }

    @Test func restartCommand() throws {
        #expect(try PrivilegedCommand.restart() == "'/bin/launchctl' 'kickstart' '-k' 'system/net.patchmon.agent'")
    }

    @Test func secretFileIsPrivate() throws {
        let file = try SecretFile.create(contents: "tok")
        defer { file.remove() }
        let fileMode = try FileManager.default.attributesOfItem(atPath: file.path)[.posixPermissions] as? Int
        let dirMode = try FileManager.default.attributesOfItem(atPath: file.directory)[.posixPermissions] as? Int
        #expect(fileMode == 0o600)
        #expect(dirMode == 0o700)
        #expect(try String(contentsOfFile: file.path, encoding: .utf8) == "tok\n")
        file.remove()
        #expect(!FileManager.default.fileExists(atPath: file.directory))
    }

    private func fakeBinary() throws -> String {
        let path = NSTemporaryDirectory() + "fake-agent-\(UUID().uuidString)"
        let script = """
        #!/bin/sh
        IFS='|'; printf '%s|stdin=%s\\n' "$*" "$(cat)"
        """
        try script.write(toFile: path, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: path)
        return path
    }
}
