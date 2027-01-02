import Foundation

extension EnrolmentCode.DecodeError {
    public var message: String {
        switch self {
        case .empty: "Paste an enrolment code."
        case .tooLong: "That code is too long to be an enrolment code."
        case .notBase64, .notJSON: "That is not a valid enrolment code."
        case .missingToken: "The enrolment code has no token."
        case .invalidURL: "The enrolment code contains an invalid server URL."
        case .unsupportedScheme: "The server URL must start with http:// or https://."
        }
    }
}

public enum AdminScriptOutcome: Equatable, Sendable {
    case succeeded
    case cancelled
    case failed(String)

    public init(_ result: ProcessResult) {
        if result.status == 0 {
            self = .succeeded
        } else if result.stderr.contains("(-128)") {
            self = .cancelled
        } else {
            self = .failed(Self.cleanMessage(result.stderr))
        }
    }

    static func cleanMessage(_ stderr: String) -> String {
        var message = stderr.trimmingCharacters(in: .whitespacesAndNewlines)
        if let range = message.range(of: #"^\d+:\d+: execution error: "#, options: .regularExpression) {
            message.removeSubrange(range)
        }
        if let range = message.range(of: #"\s*\(-?\d+\)$"#, options: .regularExpression) {
            message.removeSubrange(range)
        }
        return message.isEmpty ? "The command failed." : message
    }
}
