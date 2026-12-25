public enum AgentPaths {
    public static let binary = "/usr/local/libexec/patchmon/patchmon-agent"
    public static let daemonLabel = "net.patchmon.agent"
    public static let daemonTarget = "system/\(daemonLabel)"
    public static let statusFile = "/Library/Application Support/PatchMon/status.json"
    public static let logFile = "/Library/Logs/PatchMon/agent.log"
    public static let urlScheme = "patchmon-agent"

    public static func logCandidates(statusLogFile: String?) -> [String] {
        [statusLogFile, logFile].compactMap { $0 }
    }
}
