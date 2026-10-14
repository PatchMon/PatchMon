public enum AgentState: Equatable, Sendable {
    case notInstalled
    case notRunning
    case notEnrolled
    case disconnected
    case connected

    public init(status: AgentStatus?, daemonLoaded: Bool, binaryInstalled: Bool) {
        if !binaryInstalled && status == nil && !daemonLoaded {
            self = .notInstalled
        } else if !daemonLoaded {
            self = status?.enrolled == true ? .notRunning : .notEnrolled
        } else if status?.enrolled != true {
            self = .notEnrolled
        } else if status?.connected == true {
            self = .connected
        } else {
            self = .disconnected
        }
    }

    public var title: String {
        switch self {
        case .notInstalled: "Agent not installed"
        case .notRunning: "Agent not running"
        case .notEnrolled: "Not enrolled"
        case .disconnected: "Disconnected"
        case .connected: "Connected"
        }
    }

    public var symbolName: String {
        switch self {
        case .connected: "shield.lefthalf.filled"
        case .notEnrolled: "shield"
        case .disconnected: "shield.slash"
        case .notInstalled, .notRunning: "exclamationmark.shield"
        }
    }

    public enum Badge: Equatable, Sendable {
        case none
        case attention
        case off
    }

    public var badge: Badge {
        switch self {
        case .connected: .none
        case .notEnrolled, .disconnected: .attention
        case .notInstalled, .notRunning: .off
        }
    }

    public var canEnrol: Bool {
        self != .notInstalled
    }
}
