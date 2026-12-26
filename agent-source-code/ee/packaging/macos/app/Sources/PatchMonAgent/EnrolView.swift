import PatchMonAgentCore
import SwiftUI

struct EnrolView: View {
    @ObservedObject var model: EnrolModel
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(model.replacing ? "Re-enrol this Mac" : "Enrol this Mac")
                .font(.title2.bold())
            Text("Paste the enrolment code from this host's page in PatchMon.")
                .foregroundStyle(.secondary)
            if let note = model.lockNote {
                Label(note, systemImage: "lock.fill")
                    .foregroundStyle(.secondary)
            }
            pendingLinkNotice
            TextField("Enrolment code", text: $model.codeText, axis: .vertical)
                .lineLimit(3...6)
                .font(.system(.body, design: .monospaced))
                .textFieldStyle(.roundedBorder)
                .disabled(model.phase == .running || model.phase == .succeeded)
            decodedSummary
            phaseStatus
            buttons
        }
        .padding(20)
        .frame(width: 480)
    }

    @ViewBuilder
    private var buttons: some View {
        HStack {
            Spacer()
            if model.phase == .succeeded {
                Button("Done", action: close)
                    .keyboardShortcut(.defaultAction)
            } else {
                Button("Cancel", action: close)
                    .keyboardShortcut(.cancelAction)
                    .disabled(model.phase == .running)
                if EnrolPolicy.enrolIsDefaultButton(origin: model.origin) {
                    Button(enrolTitle, action: enrol)
                        .keyboardShortcut(.defaultAction)
                        .disabled(!model.canEnrol)
                } else {
                    Button(enrolTitle, action: enrol)
                        .disabled(!model.canEnrol)
                }
            }
        }
    }

    private var enrolTitle: String {
        model.replacing ? "Re-enrol" : "Enrol"
    }

    private func enrol() {
        Task { await model.enrol() }
    }

    @ViewBuilder
    private var pendingLinkNotice: some View {
        if model.pendingLinkCode != nil {
            GroupBox {
                VStack(alignment: .leading, spacing: 8) {
                    Label("Another enrolment code was opened from a link.", systemImage: "link.badge.plus")
                        .font(.headline)
                    if let host = model.pendingServerHost {
                        Text("Server: ") + Text(host).bold()
                    } else {
                        Text("The new code is not valid.").foregroundStyle(.secondary)
                    }
                    Text("Your current code has been kept. Only use the new one if you started this from your PatchMon server.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                    HStack {
                        Spacer()
                        Button("Dismiss") { model.dismissPendingLinkCode() }
                        Button("Use New Code") { model.acceptPendingLinkCode() }
                            .disabled(model.pendingServerHost == nil || model.phase == .running)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    @ViewBuilder
    private var decodedSummary: some View {
        switch model.decoded {
        case .success(let code):
            GroupBox {
                VStack(alignment: .leading, spacing: 8) {
                    LabeledContent("Server", value: code.serverURL.absoluteString)
                    if model.origin == .link {
                        linkWarning(host: code.serverURL.host ?? code.serverURL.absoluteString)
                    }
                    if code.skipSSLVerify {
                        Label("TLS certificate verification will be disabled.", systemImage: "exclamationmark.triangle.fill")
                            .foregroundStyle(.orange)
                    }
                    if code.installMacTools {
                        Label("Homebrew will be installed if it is missing.", systemImage: "shippingbox")
                    }
                    if model.replacing {
                        replaceConfirmation(newServer: code.serverURL.absoluteString)
                    }
                    if EnrolPolicy.needsInsecureConfirmation(code, origin: model.origin) {
                        Toggle("I understand this server's certificate will not be verified", isOn: $model.insecureConfirmed)
                            .toggleStyle(.checkbox)
                            .disabled(model.phase == .running)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            Text("Check this is your PatchMon server. You will be asked for an administrator password.")
                .font(.callout)
                .foregroundStyle(.secondary)
        case .failure(.empty):
            EmptyView()
        case .failure(let error):
            Label(error.message, systemImage: "xmark.octagon.fill")
                .foregroundStyle(.red)
        }
    }

    private func replaceConfirmation(newServer: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Label {
                if let current = model.currentServer, !current.isEmpty {
                    Text("This Mac is enrolled with ") + Text(current).bold()
                        + Text(". Re-enrolling replaces that enrolment and its credentials with this server.")
                } else {
                    Text("This Mac is already enrolled. Re-enrolling replaces its current enrolment and credentials.")
                }
            } icon: {
                Image(systemName: "arrow.triangle.2.circlepath")
            }
            .foregroundStyle(.orange)
            Toggle("Replace the current enrolment with \(newServer)", isOn: $model.replaceConfirmed)
                .toggleStyle(.checkbox)
                .disabled(model.phase == .running)
        }
    }

    private func linkWarning(host: String) -> some View {
        Label {
            VStack(alignment: .leading, spacing: 4) {
                Text("This code was opened from a link. Only continue if you started this from your PatchMon server.")
                Text("Server: ") + Text(host).bold()
            }
        } icon: {
            Image(systemName: "link")
        }
        .foregroundStyle(.orange)
    }

    @ViewBuilder
    private var phaseStatus: some View {
        switch model.phase {
        case .editing:
            EmptyView()
        case .running:
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Enrolling…")
            }
        case .succeeded:
            Label("This Mac is enrolled.", systemImage: "checkmark.circle.fill")
                .foregroundStyle(.green)
        case .failed(let message):
            Label(message, systemImage: "xmark.octagon.fill")
                .foregroundStyle(.red)
                .textSelection(.enabled)
        }
    }
}
