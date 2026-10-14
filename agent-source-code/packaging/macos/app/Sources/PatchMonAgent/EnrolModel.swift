import Foundation
import PatchMonAgentCore

@MainActor
final class EnrolModel: ObservableObject {
    enum Phase: Equatable {
        case editing
        case running
        case succeeded
        case failed(String)
    }

    @Published var codeText: String
    @Published private(set) var phase: Phase = .editing

    var onFinished: @MainActor () -> Void = {}

    init(codeText: String = "") {
        self.codeText = codeText
    }

    var decoded: Result<EnrolmentCode, EnrolmentCode.DecodeError> {
        Result { () throws(EnrolmentCode.DecodeError) in try EnrolmentCode.decode(codeText) }
    }

    func reset(codeText: String) {
        self.codeText = codeText
        phase = .editing
    }

    func enrol() async {
        guard phase != .running, case .success(let code) = decoded else { return }
        phase = .running
        let snapshot = await StatusSnapshot.probe()
        guard snapshot.binaryInstalled else {
            phase = .failed("The PatchMon agent is not installed at \(AgentPaths.binary).")
            return
        }
        do {
            let file = try SecretFile.create(contents: code.token)
            defer { file.remove() }
            let command = try PrivilegedCommand.enrol(
                serverURL: code.serverURL.absoluteString,
                skipSSLVerify: code.skipSSLVerify,
                tokenFile: file.path,
                installService: !snapshot.daemonLoaded
            )
            let result = try await ProcessRunner.runAdminShell(command)
            switch AdminScriptOutcome(result) {
            case .succeeded:
                phase = .succeeded
                onFinished()
            case .cancelled:
                phase = .editing
            case .failed(let message):
                phase = .failed(message)
            }
        } catch {
            phase = .failed(error.localizedDescription)
        }
    }
}
