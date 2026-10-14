public enum CodeOrigin: Equatable, Sendable {
    case typed
    case link

    public static func resolve(text: String, linkText: String?) -> CodeOrigin {
        guard let linkText, !trimmed(linkText).isEmpty, trimmed(text) == trimmed(linkText) else { return .typed }
        return .link
    }
}

public enum IncomingLinkAction: Equatable, Sendable {
    case fill
    case offer
    case ignore
}

public enum EnrolPolicy {
    public static func incomingLink(_ incoming: String, currentText: String, isRunning: Bool) -> IncomingLinkAction {
        if isRunning || trimmed(incoming).isEmpty || trimmed(incoming) == trimmed(currentText) { return .ignore }
        return trimmed(currentText).isEmpty ? .fill : .offer
    }

    public static let lockedMessage = "Enrolment managed by your organisation"

    public static func menuEnrolEnabled(state: AgentState, locked: Bool) -> Bool {
        state.canEnrol && !locked
    }

    public static func needsInsecureConfirmation(_ code: EnrolmentCode, origin: CodeOrigin) -> Bool {
        origin == .link && code.skipSSLVerify
    }

    public static func enrolIsDefaultButton(origin: CodeOrigin) -> Bool {
        origin == .typed
    }

    public static func canEnrol(
        _ decoded: Result<EnrolmentCode, EnrolmentCode.DecodeError>,
        origin: CodeOrigin,
        insecureConfirmed: Bool,
        replacing: Bool = false,
        replaceConfirmed: Bool = false,
        locked: Bool = false,
        isRunning: Bool
    ) -> Bool {
        guard !isRunning, !locked, case .success(let code) = decoded else { return false }
        if replacing && !replaceConfirmed { return false }
        return !needsInsecureConfirmation(code, origin: origin) || insecureConfirmed
    }

    public static func isAlreadyEnrolledError(_ message: String) -> Bool {
        message.localizedCaseInsensitiveContains("already enrolled")
            && !message.localizedCaseInsensitiveContains("lock")
            && !message.localizedCaseInsensitiveContains("managed")
    }
}

private func trimmed(_ value: String) -> String {
    value.trimmingCharacters(in: .whitespacesAndNewlines)
}
