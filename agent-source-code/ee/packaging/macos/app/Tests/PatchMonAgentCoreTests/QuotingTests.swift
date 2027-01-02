import Foundation
import Testing
@testable import PatchMonAgentCore

private let hostile = [
    "plain",
    "",
    "it's",
    "'",
    "''",
    "a\"b",
    "back\\slash\\",
    "$(touch /tmp/pwned) `id` ${HOME}",
    "semi; rm -rf / && echo | cat > x",
    "new\nline",
    "tab\tand * glob ?",
    "https://pm.example.com/path?a=1&b='2'#frag",
    "\\\"'\\'\"",
    "ünïcødé 🔐",
]

@Suite struct QuotingTests {
    @Test func quotesSingleQuotes() throws {
        #expect(try ShellQuote.quote("it's") == #"'it'\''s'"#)
        #expect(try ShellQuote.quote("") == "''")
    }

    @Test func rejectsNUL() {
        #expect(throws: QuoteError.containsNUL) { try ShellQuote.quote("a\0b") }
        #expect(throws: QuoteError.containsNUL) { try AppleScriptQuote.string("a\0b") }
    }

    @Test(arguments: hostile)
    func shellRoundTrip(value: String) async throws {
        let result = try await ProcessRunner.run("/bin/sh", ["-c", "printf %s " + (try ShellQuote.quote(value))])
        #expect(result.status == 0)
        #expect(result.stdout == value)
    }

    @Test(arguments: hostile)
    func appleScriptShellRoundTrip(value: String) async throws {
        let command = "printf %s " + (try ShellQuote.quote(value))
        let script = "do shell script \(try AppleScriptQuote.string(command)) without altering line endings"
        let result = try await ProcessRunner.run("/usr/bin/osascript", ["-e", script])
        #expect(result.status == 0, "\(result.stderr)")
        #expect(result.stdout == value + "\n")
    }

    @Test func adminScriptWrapsCommand() throws {
        #expect(try AppleScriptQuote.adminShellScript(#"echo "hi""#) == #"do shell script "echo \"hi\"" with administrator privileges"#)
    }
}
