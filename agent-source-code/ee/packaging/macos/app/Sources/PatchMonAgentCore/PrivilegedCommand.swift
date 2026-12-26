public enum PrivilegedCommand {
    public static func enrol(
        code: EnrolmentCode,
        tokenFile: String,
        installService: Bool,
        force: Bool = false,
        binary: String = AgentPaths.binary
    ) throws -> String {
        try enrol(
            serverURL: code.serverURL.absoluteString,
            skipSSLVerify: code.skipSSLVerify,
            installMacTools: code.installMacTools,
            tokenFile: tokenFile,
            installService: installService,
            force: force,
            binary: binary
        )
    }

    static func enrol(
        serverURL: String,
        skipSSLVerify: Bool,
        installMacTools: Bool = false,
        tokenFile: String,
        installService: Bool,
        force: Bool = false,
        binary: String = AgentPaths.binary
    ) throws -> String {
        var arguments = [binary, "enroll", "--url", serverURL, "--bootstrap-token-stdin"]
        if skipSSLVerify { arguments.append("--skip-ssl-verify") }
        if installMacTools { arguments.append("--install-mac-tools") }
        if force { arguments.append("--force") }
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
