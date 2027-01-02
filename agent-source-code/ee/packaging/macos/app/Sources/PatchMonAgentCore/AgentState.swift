public enum AgentState: Equatable, Sendable {
    case notInstalled
    case notRunning
    case notEnrolled
    case notResponding
    case connecting
    case disconnected
    case connected

    public init(status: AgentStatus?, daemonLoaded: Bool, binaryInstalled: Bool, heartbeatStale: Bool = false) {
        if !binaryInstalled && status == nil && !daemonLoaded {
            self = .notInstalled
        } else if !daemonLoaded {
            self = status?.enrolled == true ? .notRunning : .notEnrolled
        } else if heartbeatStale {
            self = .notResponding
        } else if status?.enrolled != true {
            self = .notEnrolled
        } else if status?.connected == true {
            self = .connected
        } else if status?.updatedAt != nil && status?.disconnectedSince == nil && status?.connectionError == nil {
            self = .connecting
        } else {
            self = .disconnected
        }
    }

    public var title: String {
        switch self {
        case .notInstalled: "Agent not installed"
        case .notRunning: "Agent not running"
        case .notEnrolled: "Not enrolled"
        case .notResponding: "Agent not responding"
        case .connecting: "Connecting…"
        case .disconnected: "Can't connect to the server"
        case .connected: "Connected"
        }
    }

    public var symbolName: String {
        switch self {
        case .connected: "shield.lefthalf.filled"
        case .notEnrolled: "shield"
        case .connecting, .disconnected: "shield.slash"
        case .notInstalled, .notRunning, .notResponding: "exclamationmark.shield"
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
        case .notEnrolled, .connecting, .disconnected: .attention
        case .notInstalled, .notRunning, .notResponding: .off
        }
    }

    public var canEnrol: Bool {
        self != .notInstalled
    }
}
