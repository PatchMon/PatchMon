import Foundation
import Testing
@testable import PatchMonAgentCore

private func encode(_ json: String) -> String {
    Data(json.utf8).base64EncodedString()
        .replacingOccurrences(of: "+", with: "-")
        .replacingOccurrences(of: "/", with: "_")
        .replacingOccurrences(of: "=", with: "")
}

@Suite struct EnrolmentCodeTests {
    @Test func decodesValidCode() throws {
        let code = try EnrolmentCode.decode(encode(#"{"url":"https://pm.example.com","token":"abc123","skip_ssl_verify":true}"#))
        #expect(code.serverURL.absoluteString == "https://pm.example.com")
        #expect(code.token == "abc123")
        #expect(code.skipSSLVerify)
    }

    @Test func defaultsSkipSSLToFalse() throws {
        let code = try EnrolmentCode.decode(encode(#"{"url":"http://10.0.0.5:3000","token":"t"}"#))
        #expect(!code.skipSSLVerify)
    }

    @Test(arguments: [
        (#"{"url":"https://a.b","token":"t","mac_tools":true}"#, true),
        (#"{"url":"https://a.b","token":"t","mac_tools":false}"#, false),
        (#"{"url":"https://a.b","token":"t"}"#, false),
    ])
    func decodesInstallHomebrew(json: String, expected: Bool) throws {
        #expect(try EnrolmentCode.decode(encode(json)).installMacTools == expected)
    }

    @Test func toleratesWhitespaceAndPadding() throws {
        let padded = Data(#"{"url":"https://a.b","token":"t"}"#.utf8).base64EncodedString()
        let code = try EnrolmentCode.decode("  \n\(padded)\n ")
        #expect(code.serverURL.host == "a.b")
    }

    @Test func acceptsURLSchemeLink() throws {
        let raw = encode(#"{"url":"https://a.b","token":"t"}"#)
        let code = try EnrolmentCode.decode("patchmon-agent://enrol?code=\(raw)")
        #expect(code.token == "t")
    }

    @Test(arguments: [
        ("", EnrolmentCode.DecodeError.empty),
        ("!!!not base64!!!", .notBase64),
        (encode("not json"), .notJSON),
        (encode(#"{"url":"https://a.b","token":"  "}"#), .missingToken),
        (encode(#"{"url":"https://a.b","token":"a\nb"}"#), .missingToken),
        (encode(#"{"url":"file:///etc/passwd","token":"t"}"#), .invalidURL),
        (encode(#"{"url":"ftp://a.b","token":"t"}"#), .unsupportedScheme),
        (encode(#"{"url":"javascript://a.b","token":"t"}"#), .unsupportedScheme),
        (encode(#"{"url":"https://a.b/x y","token":"t"}"#), .invalidURL),
        (encode(#"{"url":"not a url","token":"t"}"#), .invalidURL),
        ("patchmon-agent://enrol", .empty),
    ])
    func rejectsInvalidCodes(input: String, expected: EnrolmentCode.DecodeError) {
        #expect(throws: expected) { try EnrolmentCode.decode(input) }
    }

    @Test func rejectsOversizedCode() {
        #expect(throws: EnrolmentCode.DecodeError.tooLong) {
            try EnrolmentCode.decode(String(repeating: "A", count: EnrolmentCode.maxLength + 1))
        }
    }
}
