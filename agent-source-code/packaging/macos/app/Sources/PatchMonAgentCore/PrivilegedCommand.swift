public enum PrivilegedCommand {
    public static func enrol(
        serverURL: String,
        skipSSLVerify: Bool,
        tokenFile: String,
        installService: Bool,
        binary: String = AgentPaths.binary
    ) throws -> String {
        var arguments = [binary, "enroll", "--url", serverURL, "--bootstrap-token-stdin"]
        if skipSSLVerify { arguments.append("--skip-ssl-verify") }
        var command = try ShellQuote.join(arguments) + " < " + ShellQuote.quote(tokenFile)
        if installService {
            command += " && " + (try ShellQuote.join([binary, "service", "install"]))
        }
        return command
    }

    public static func restart() throws -> String {
        try ShellQuote.join(["/bin/launchctl", "kickstart", "-k", AgentPaths.daemonTarget])
    }
}
