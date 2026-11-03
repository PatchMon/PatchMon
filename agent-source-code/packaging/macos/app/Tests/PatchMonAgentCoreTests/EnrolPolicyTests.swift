import Foundation
import Testing
@testable import PatchMonAgentCore

private func code(skipSSL: Bool) throws -> EnrolmentCode {
    let json = #"{"url":"https://pm.example.com","token":"t","skip_ssl_verify":\#(skipSSL)}"#
    let raw = Data(json.utf8).base64EncodedString()
    return try EnrolmentCode.decode(raw)
}

@Suite struct EnrolPolicyTests {
    @Test func linkFillsOnlyAnEmptyField() {
        #expect(EnrolPolicy.incomingLink("abc", currentText: "", isRunning: false) == .fill)
        #expect(EnrolPolicy.incomingLink("abc", currentText: "  \n", isRunning: false) == .fill)
    }

    @Test func linkNeverOverwritesExistingCode() {
        #expect(EnrolPolicy.incomingLink("evil", currentText: "mine", isRunning: false) == .offer)
    }

    @Test func linkIgnoredWhileRunningEmptyOrDuplicate() {
        #expect(EnrolPolicy.incomingLink("abc", currentText: "", isRunning: true) == .ignore)
        #expect(EnrolPolicy.incomingLink("abc", currentText: "mine", isRunning: true) == .ignore)
        #expect(EnrolPolicy.incomingLink(" ", currentText: "mine", isRunning: false) == .ignore)
        #expect(EnrolPolicy.incomingLink("abc\n", currentText: "abc", isRunning: false) == .ignore)
    }

    @Test func originFollowsWhetherTextStillMatchesLink() {
        #expect(CodeOrigin.resolve(text: "abc", linkText: nil) == .typed)
        #expect(CodeOrigin.resolve(text: "abc", linkText: "abc") == .link)
        #expect(CodeOrigin.resolve(text: " abc\n", linkText: "abc") == .link)
        #expect(CodeOrigin.resolve(text: "mine", linkText: "abc") == .typed)
        #expect(CodeOrigin.resolve(text: "", linkText: "") == .typed)
    }

    @Test func enrolIsDefaultOnlyForTypedCodes() {
        #expect(EnrolPolicy.enrolIsDefaultButton(origin: .typed))
        #expect(!EnrolPolicy.enrolIsDefaultButton(origin: .link))
    }

    @Test func insecureLinkCodeNeedsConfirmation() throws {
        let insecure = try code(skipSSL: true)
        #expect(EnrolPolicy.needsInsecureConfirmation(insecure, origin: .link))
        #expect(!EnrolPolicy.needsInsecureConfirmation(insecure, origin: .typed))
        #expect(!EnrolPolicy.needsInsecureConfirmation(try code(skipSSL: false), origin: .link))
    }

    @Test func reEnrolNeedsReplaceConfirmation() throws {
        let secure: Result<EnrolmentCode, EnrolmentCode.DecodeError> = .success(try code(skipSSL: false))
        #expect(!EnrolPolicy.canEnrol(secure, origin: .typed, insecureConfirmed: false, replacing: true, replaceConfirmed: false, isRunning: false))
        #expect(EnrolPolicy.canEnrol(secure, origin: .typed, insecureConfirmed: false, replacing: true, replaceConfirmed: true, isRunning: false))
        let insecureLink: Result<EnrolmentCode, EnrolmentCode.DecodeError> = .success(try code(skipSSL: true))
        #expect(!EnrolPolicy.canEnrol(insecureLink, origin: .link, insecureConfirmed: false, replacing: true, replaceConfirmed: true, isRunning: false))
        #expect(EnrolPolicy.canEnrol(insecureLink, origin: .link, insecureConfirmed: true, replacing: true, replaceConfirmed: true, isRunning: false))
    }

    @Test func detectsAlreadyEnrolledError() {
        #expect(EnrolPolicy.isAlreadyEnrolledError("this Mac is already enrolled; use --force to replace its credentials"))
        #expect(!EnrolPolicy.isAlreadyEnrolledError("bootstrap token expired"))
    }

    @Test func canEnrolGating() throws {
        let insecure: Result<EnrolmentCode, EnrolmentCode.DecodeError> = .success(try code(skipSSL: true))
        let secure: Result<EnrolmentCode, EnrolmentCode.DecodeError> = .success(try code(skipSSL: false))
        #expect(!EnrolPolicy.canEnrol(insecure, origin: .link, insecureConfirmed: false, isRunning: false))
        #expect(EnrolPolicy.canEnrol(insecure, origin: .link, insecureConfirmed: true, isRunning: false))
        #expect(EnrolPolicy.canEnrol(insecure, origin: .typed, insecureConfirmed: false, isRunning: false))
        #expect(EnrolPolicy.canEnrol(secure, origin: .link, insecureConfirmed: false, isRunning: false))
        #expect(!EnrolPolicy.canEnrol(secure, origin: .typed, insecureConfirmed: false, isRunning: true))
        #expect(!EnrolPolicy.canEnrol(.failure(.notJSON), origin: .typed, insecureConfirmed: true, isRunning: false))
    }
}
