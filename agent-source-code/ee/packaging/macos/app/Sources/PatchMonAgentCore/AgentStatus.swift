import Foundation

public struct AgentStatus: Decodable, Equatable, Sendable {
    public struct PackageCounts: Decodable, Equatable, Sendable {
        public var total: Int?
        public var outdated: Int?
        public var security: Int?
    }

    public var version: String?
    public var serverURL: String?
    public var hostname: String?
    public var enrolled: Bool?
    public var connected: Bool?
    public var updatedAt: Date?
    public var disconnectedSince: Date?
    public var connectionError: String?
    public var lastReportAt: Date?
    public var lastError: String?
    public var packageCounts: PackageCounts?
    public var rebootRequired: Bool?
    public var logFile: String?
    public var docker: DockerStatus?
    public var appStore: AppStoreStatus?
    public var compliance: ComplianceStatus?
    public var enrolmentLocked: Bool?
    public var macTools: MacToolsStatus?

    enum CodingKeys: String, CodingKey {
        case version, hostname, enrolled, connected
        case serverURL = "server_url"
        case updatedAt = "updated_at"
        case disconnectedSince = "disconnected_since"
        case connectionError = "connection_error"
        case lastReportAt = "last_report_at"
        case lastError = "last_error"
        case packageCounts = "package_counts"
        case rebootRequired = "reboot_required"
        case logFile = "log_file"
        case docker, compliance
        case appStore = "app_store"
        case enrolmentLocked = "enrolment_locked"
        case macTools = "mac_tools"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = c.text(.version)
        serverURL = c.text(.serverURL)
        hostname = c.text(.hostname)
        enrolled = try? c.decodeIfPresent(Bool.self, forKey: .enrolled)
        connected = try? c.decodeIfPresent(Bool.self, forKey: .connected)
        updatedAt = c.text(.updatedAt).flatMap(Self.parseDate)
        disconnectedSince = c.text(.disconnectedSince).flatMap(Self.parseDate)
        connectionError = c.text(.connectionError)
        lastReportAt = c.text(.lastReportAt).flatMap(Self.parseDate)
        lastError = c.text(.lastError)
        packageCounts = try? c.decodeIfPresent(PackageCounts.self, forKey: .packageCounts)
        rebootRequired = try? c.decodeIfPresent(Bool.self, forKey: .rebootRequired)
        logFile = c.text(.logFile).flatMap { $0.hasPrefix("/") ? $0 : nil }
        docker = c.lenient(DockerStatus.self, .docker)
        appStore = c.lenient(AppStoreStatus.self, .appStore)
        compliance = c.lenient(ComplianceStatus.self, .compliance)
        enrolmentLocked = c.lenient(Bool.self, .enrolmentLocked)
        macTools = c.lenient(MacToolsStatus.self, .macTools)
    }

    public static func decode(_ data: Data) -> AgentStatus? {
        try? JSONDecoder().decode(AgentStatus.self, from: data)
    }

    static func parseDate(_ string: String) -> Date? {
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: string) { return date }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        if let date = plain.date(from: string) { return date }
        return trimmedNanoseconds(string).flatMap(fractional.date(from:))
    }

    private static func trimmedNanoseconds(_ string: String) -> String? {
        guard let dot = string.firstIndex(of: ".") else { return nil }
        let digits = string[string.index(after: dot)...].prefix(while: \.isNumber)
        guard digits.count > 3 else { return nil }
        return string.replacingCharacters(in: dot..<digits.endIndex, with: "." + digits.prefix(3))
    }
}
