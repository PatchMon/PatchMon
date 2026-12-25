public enum QuoteError: Error, Equatable {
    case containsNUL
}

public enum ShellQuote {
    public static func quote(_ value: String) throws -> String {
        guard !value.contains("\0") else { throw QuoteError.containsNUL }
        return "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    public static func join(_ arguments: [String]) throws -> String {
        try arguments.map(quote).joined(separator: " ")
    }
}

public enum AppleScriptQuote {
    public static func string(_ value: String) throws -> String {
        guard !value.contains("\0") else { throw QuoteError.containsNUL }
        let escaped = value
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "\"", with: "\\\"")
        return "\"" + escaped + "\""
    }

    public static func adminShellScript(_ command: String) throws -> String {
        "do shell script \(try string(command)) with administrator privileges"
    }
}
