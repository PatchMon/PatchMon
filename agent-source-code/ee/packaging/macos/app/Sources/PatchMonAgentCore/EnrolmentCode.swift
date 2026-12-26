import Foundation

public struct EnrolmentCode: Equatable, Sendable {
    public let serverURL: URL
    public let token: String
    public let skipSSLVerify: Bool
    public let installMacTools: Bool

    public enum DecodeError: Error, Equatable {
        case empty
        case tooLong
        case notBase64
        case notJSON
        case missingToken
        case invalidURL
        case unsupportedScheme
    }

    private struct Payload: Decodable {
        let url: String
        let token: String
        let skip_ssl_verify: Bool?
        let mac_tools: Bool?
    }

    static let maxLength = 8192

    public static func decode(_ input: String) throws(DecodeError) -> EnrolmentCode {
        let raw = extractCode(from: input.trimmingCharacters(in: .whitespacesAndNewlines))
        guard !raw.isEmpty else { throw .empty }
        guard raw.count <= maxLength else { throw .tooLong }
        guard let data = base64URLDecode(raw) else { throw .notBase64 }
        guard let payload = try? JSONDecoder().decode(Payload.self, from: data) else { throw .notJSON }
        let token = payload.token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !token.isEmpty, !token.contains(where: \.isNewline) else { throw .missingToken }
        let url = try validateServerURL(payload.url)
        return EnrolmentCode(
            serverURL: url,
            token: token,
            skipSSLVerify: payload.skip_ssl_verify ?? false,
            installMacTools: payload.mac_tools ?? false
        )
    }

    public static func validateServerURL(_ string: String) throws(DecodeError) -> URL {
        let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.unicodeScalars.contains(where: { CharacterSet.whitespacesAndNewlines.union(.controlCharacters).contains($0) }),
              let components = URLComponents(string: trimmed),
              let scheme = components.scheme?.lowercased(),
              let host = components.host, !host.isEmpty,
              let url = components.url
        else { throw .invalidURL }
        guard scheme == "https" || scheme == "http" else { throw .unsupportedScheme }
        return url
    }

    static func extractCode(from input: String) -> String {
        guard input.lowercased().hasPrefix("\(AgentPaths.urlScheme)://"),
              let components = URLComponents(string: input)
        else { return input }
        return components.queryItems?.first(where: { $0.name == "code" })?.value ?? ""
    }

    static func base64URLDecode(_ string: String) -> Data? {
        var base64 = string.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        let remainder = base64.count % 4
        if remainder == 1 { return nil }
        if remainder > 0 { base64 += String(repeating: "=", count: 4 - remainder) }
        return Data(base64Encoded: base64)
    }
}
