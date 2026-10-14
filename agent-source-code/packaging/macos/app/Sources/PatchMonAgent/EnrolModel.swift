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

    @Published var codeText: String {
        didSet { if codeText != oldValue { insecureConfirmed = false } }
    }
    @Published private(set) var phase: Phase = .editing
    @Published private(set) var pendingLinkCode: String?
    @Published var insecureConfirmed = false
    @Published private(set) var replacing = false
    @Published private(set) var currentServer: String?
    @Published var replaceConfirmed = false
    @Published var locked = false

    private var linkText: String?

    var onFinished: @MainActor () -> Void = {}

    init(codeText: String = "") {
        self.codeText = codeText
    }

    var decoded: Result<EnrolmentCode, EnrolmentCode.DecodeError> {
        Self.decode(codeText)
    }

    var origin: CodeOrigin {
        CodeOrigin.resolve(text: codeText, linkText: linkText)
    }

    var pendingServerHost: String? {
        pendingLinkCode.flatMap { try? Self.decode($0).get().serverURL.host }
    }

    var canEnrol: Bool {
        EnrolPolicy.canEnrol(
            decoded,
            origin: origin,
            insecureConfirmed: insecureConfirmed,
            replacing: replacing,
            replaceConfirmed: replaceConfirmed,
            locked: locked,
            isRunning: phase == .running
        )
    }

    func clearIfIdle() {
        guard phase != .running else { return }
        codeText = ""
        linkText = nil
        pendingLinkCode = nil
        phase = .editing
    }

    func setReplacing(_ replacing: Bool, currentServer: String?) {
        guard phase != .running, replacing != self.replacing || currentServer != self.currentServer else { return }
        self.replacing = replacing
        self.currentServer = currentServer
        replaceConfirmed = false
    }

    func receiveLink(_ incoming: String) {
        switch EnrolPolicy.incomingLink(incoming, currentText: codeText, isRunning: phase == .running) {
        case .fill:
            useLinkCode(incoming)
        case .offer:
            pendingLinkCode = incoming
        case .ignore:
            break
        }
    }

    func acceptPendingLinkCode() {
        guard let pending = pendingLinkCode, phase != .running else { return }
        useLinkCode(pending)
    }

    func dismissPendingLinkCode() {
        pendingLinkCode = nil
    }

    private func useLinkCode(_ code: String) {
        linkText = code
        codeText = code
        pendingLinkCode = nil
        insecureConfirmed = false
        phase = .editing
    }

    private static func decode(_ text: String) -> Result<EnrolmentCode, EnrolmentCode.DecodeError> {
        Result { () throws(EnrolmentCode.DecodeError) in try EnrolmentCode.decode(text) }
    }

    func enrol() async {
        guard canEnrol, case .success(let code) = decoded else { return }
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
                installService: !snapshot.daemonLoaded,
                force: replacing && replaceConfirmed
            )
            let result = try await ProcessRunner.runAdminShell(command)
            switch AdminScriptOutcome(result) {
            case .succeeded:
                phase = .succeeded
                onFinished()
            case .cancelled:
                phase = .editing
            case .failed(let message) where !replacing && EnrolPolicy.isAlreadyEnrolledError(message):
                setReplacing(true, currentServer: currentServer)
                phase = .failed("This Mac is already enrolled. Confirm below to replace its current enrolment.")
            case .failed(let message):
                phase = .failed(message)
            }
        } catch {
            phase = .failed(error.localizedDescription)
        }
    }
}
