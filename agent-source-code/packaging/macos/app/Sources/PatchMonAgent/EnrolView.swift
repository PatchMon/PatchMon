import PatchMonAgentCore
import SwiftUI

struct EnrolView: View {
    @ObservedObject var model: EnrolModel
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Enrol this Mac")
                .font(.title2.bold())
            Text("Paste the enrolment code from this host's page in PatchMon.")
                .foregroundStyle(.secondary)
            TextField("Enrolment code", text: $model.codeText, axis: .vertical)
                .lineLimit(3...6)
                .font(.system(.body, design: .monospaced))
                .textFieldStyle(.roundedBorder)
                .disabled(model.phase == .running || model.phase == .succeeded)
            decodedSummary
            phaseStatus
            HStack {
                Spacer()
                if model.phase == .succeeded {
                    Button("Done", action: close)
                        .keyboardShortcut(.defaultAction)
                } else {
                    Button("Cancel", action: close)
                        .keyboardShortcut(.cancelAction)
                        .disabled(model.phase == .running)
                    Button("Enrol") { Task { await model.enrol() } }
                        .keyboardShortcut(.defaultAction)
                        .disabled(!canEnrol)
                }
            }
        }
        .padding(20)
        .frame(width: 480)
    }

    private var canEnrol: Bool {
        guard model.phase != .running, case .success = model.decoded else { return false }
        return true
    }

    @ViewBuilder
    private var decodedSummary: some View {
        switch model.decoded {
        case .success(let code):
            GroupBox {
                VStack(alignment: .leading, spacing: 8) {
                    LabeledContent("Server", value: code.serverURL.absoluteString)
                    if code.skipSSLVerify {
                        Label("TLS certificate verification will be disabled.", systemImage: "exclamationmark.triangle.fill")
                            .foregroundStyle(.orange)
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
