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
    public var lastReportAt: Date?
    public var lastError: String?
    public var packageCounts: PackageCounts?
    public var rebootRequired: Bool?
    public var logFile: String?

    enum CodingKeys: String, CodingKey {
        case version, hostname, enrolled, connected
        case serverURL = "server_url"
        case lastReportAt = "last_report_at"
        case lastError = "last_error"
        case packageCounts = "package_counts"
        case rebootRequired = "reboot_required"
        case logFile = "log_file"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String? {
            guard let value = try? c.decodeIfPresent(String.self, forKey: key) else { return nil }
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : trimmed
        }
        version = text(.version)
        serverURL = text(.serverURL)
        hostname = text(.hostname)
        enrolled = try? c.decodeIfPresent(Bool.self, forKey: .enrolled)
        connected = try? c.decodeIfPresent(Bool.self, forKey: .connected)
        lastReportAt = (try? c.decodeIfPresent(String.self, forKey: .lastReportAt)).flatMap { $0.flatMap(Self.parseDate) }
        lastError = text(.lastError)
        packageCounts = try? c.decodeIfPresent(PackageCounts.self, forKey: .packageCounts)
        rebootRequired = try? c.decodeIfPresent(Bool.self, forKey: .rebootRequired)
        logFile = text(.logFile).flatMap { $0.hasPrefix("/") ? $0 : nil }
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
