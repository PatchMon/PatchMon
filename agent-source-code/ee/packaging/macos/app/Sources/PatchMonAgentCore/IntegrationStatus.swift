import Foundation

public struct DockerStatus: Decodable, Equatable, Sendable {
    public var available: Bool?
    public var runtime: String?
    public var socket: String?
    public var containers: Int?
    public var images: Int?
    public var updates: Int?

    enum CodingKeys: String, CodingKey {
        case available, runtime, socket, containers, images, updates
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        available = c.lenient(Bool.self, .available)
        runtime = c.text(.runtime)
        socket = c.text(.socket)
        containers = c.lenient(Int.self, .containers)
        images = c.lenient(Int.self, .images)
        updates = c.lenient(Int.self, .updates)
    }
}

public struct AppStoreStatus: Decodable, Equatable, Sendable {
    public var apps: Int?
    public var outdated: Int?
    public var autoUpdate: Bool?
    public var lookupEnabled: Bool?

    enum CodingKeys: String, CodingKey {
        case apps, outdated
        case autoUpdate = "auto_update"
        case lookupEnabled = "lookup_enabled"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        apps = c.lenient(Int.self, .apps)
        outdated = c.lenient(Int.self, .outdated)
        autoUpdate = c.lenient(Bool.self, .autoUpdate)
        lookupEnabled = c.lenient(Bool.self, .lookupEnabled)
    }
}

public struct ComplianceStatus: Decodable, Equatable, Sendable {
    public var available: Bool?
    public var lastScanAt: Date?
    public var profile: String?
    public var score: Double?
    public var passed: Int?
    public var failed: Int?
    public var warn: Int?

    enum CodingKeys: String, CodingKey {
        case available, profile, score, passed, failed, warn
        case lastScanAt = "last_scan_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        available = c.lenient(Bool.self, .available)
        lastScanAt = c.text(.lastScanAt).flatMap(AgentStatus.parseDate)
        profile = c.text(.profile)
        score = c.lenient(Double.self, .score)
        passed = c.lenient(Int.self, .passed)
        failed = c.lenient(Int.self, .failed)
        warn = c.lenient(Int.self, .warn)
    }
}

extension KeyedDecodingContainer {
    func lenient<T: Decodable>(_ type: T.Type, _ key: Key) -> T? {
        (try? decodeIfPresent(type, forKey: key)) ?? nil
    }

    func text(_ key: Key) -> String? {
        guard let value = lenient(String.self, key) else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

public struct MacToolsStatus: Decodable, Equatable, Sendable {
    public enum ToolState: String, Sendable {
        case installed, installing, failed, missing
    }

    public var requested: Bool?
    public var homebrew: ToolState?
    public var mas: ToolState?
    public var lastError: String?

    enum CodingKeys: String, CodingKey {
        case requested, homebrew, mas
        case lastError = "last_error"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requested = c.lenient(Bool.self, .requested)
        homebrew = c.text(.homebrew).flatMap { ToolState(rawValue: $0.lowercased()) }
        mas = c.text(.mas).flatMap { ToolState(rawValue: $0.lowercased()) }
        lastError = c.text(.lastError)
    }
}
