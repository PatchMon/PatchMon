import Foundation

public enum StatusSummary {
    public static func docker(_ docker: DockerStatus?) -> String? {
        guard let docker, docker.available != false else { return nil }
        var parts = [count(docker.containers ?? 0, "container")]
        if let updates = docker.updates, updates > 0 {
            parts.append(count(updates, "image update"))
        }
        var line = "Docker: " + parts.joined(separator: ", ")
        if let runtime = runtimeName(docker.runtime) { line += " (\(runtime))" }
        return line
    }

    public static func runtimeName(_ id: String?) -> String? {
        switch id?.lowercased() {
        case nil, "", "other": nil
        case "docker-desktop": "Docker Desktop"
        case "orbstack": "OrbStack"
        case "colima": "Colima"
        case "rancher": "Rancher Desktop"
        case let other?: other
        }
    }

    public static func shortProfile(_ profile: String?) -> String? {
        guard let profile else { return nil }
        guard let range = profile.range(of: #"\s*\(via [^)]*\)$"#, options: .regularExpression) else { return profile }
        let short = String(profile[..<range.lowerBound])
        return short.isEmpty ? profile : short
    }

    public static func appStore(_ appStore: AppStoreStatus?) -> String? {
        guard let appStore, let apps = appStore.apps, apps > 0 else { return nil }
        var parts = [count(apps, "app")]
        if appStore.lookupEnabled != false, let outdated = appStore.outdated {
            parts.append(outdated > 0 ? count(outdated, "update") : "up to date")
        }
        if appStore.autoUpdate == false { parts.append("auto-update off") }
        return "App Store: " + parts.joined(separator: ", ")
    }

    public struct MacToolsLine: Equatable, Sendable {
        public let text: String
        public let details: String?
    }

    public static func macTools(_ tools: MacToolsStatus?) -> MacToolsLine? {
        guard let tools, tools.requested == true else { return nil }
        let states = [("Homebrew", tools.homebrew), ("mas", tools.mas)].compactMap { name, state in state.map { (name, $0) } }
        let failed = states.filter { $0.1 == .failed }.map(\.0)
        if !failed.isEmpty {
            return MacToolsLine(text: joined(failed) + " install failed", details: tools.lastError)
        }
        let pending = states.filter { $0.1 == .installing || $0.1 == .missing }.map(\.0)
        guard !pending.isEmpty else { return nil }
        return MacToolsLine(text: "Setting up " + joined(pending) + "…", details: nil)
    }

    private static func joined(_ names: [String]) -> String {
        names.joined(separator: " and ")
    }

    public static let appStoreUpdatesURL = URL(string: "macappstore://showUpdatesPage")!

    public static func showsAppStoreUpdates(_ appStore: AppStoreStatus?) -> Bool {
        guard let appStore, appStore.lookupEnabled != false, let outdated = appStore.outdated else { return false }
        return outdated > 0
    }

    public static func compliance(_ compliance: ComplianceStatus?, now: Date, locale: Locale = .current) -> String? {
        guard let compliance, compliance.available != false else { return nil }
        guard let scanned = compliance.lastScanAt else {
            return "Compliance: " + [shortProfile(compliance.profile), "not scanned yet"].compactMap { $0 }.joined(separator: ", ")
        }
        var parts: [String] = []
        if let profile = shortProfile(compliance.profile) { parts.append(profile) }
        if let score = compliance.score {
            var scoreText = "\(Int(score.rounded()))%"
            if let warn = compliance.warn, warn > 0 { scoreText += " (\(count(warn, "warning")))" }
            parts.append(scoreText)
        }
        parts.append(relative(scanned, now: now, locale: locale))
        return "Compliance: " + parts.joined(separator: ", ")
    }

    public static func relative(_ date: Date, now: Date, locale: Locale = .current) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        formatter.locale = locale
        return formatter.localizedString(for: min(date, now), relativeTo: now)
    }

    public static func connection(
        _ state: AgentState, _ status: AgentStatus?, now: Date, locale: Locale = .current, timeZone: TimeZone = .current
    ) -> [String] {
        func moment(_ date: Date) -> String {
            var style = Date.FormatStyle(date: .abbreviated, time: .shortened, locale: locale)
            style.timeZone = timeZone
            return "\(date.formatted(style)) (\(relative(date, now: now, locale: locale)))"
        }
        switch state {
        case .disconnected:
            return [
                status?.disconnectedSince.map { "Since: \(moment($0))" },
                status?.connectionError.map { "Reason: \($0.prefix(120))" },
            ].compactMap { $0 }
        case .notResponding:
            return [status?.updatedAt.map { "Last sign of life: \(moment($0))" }, "Use Restart Agent to start it again"].compactMap { $0 }
        default:
            return []
        }
    }

    static func count(_ n: Int, _ noun: String) -> String {
        "\(n) \(noun)\(n == 1 ? "" : "s")"
    }
}
