import SwiftUI

/// The SSH add flow in the repo list (rc2 K): the deploy key to add at the host, then the host key to confirm.
struct SSHAddSection: View {
    @Environment(AppModel.self) private var model
    let pending: PendingSSH

    var body: some View {
        Section {
            switch pending.stage {
            case .deployKey: deployKey
            case .hostKey(let hk): hostKey(hk)
            }
            if let problem = pending.problem {
                Text(problem).font(.callout).foregroundStyle(.red).accessibilityIdentifier("sshProblem")
                if let alt = pending.alternative {
                    Text(SSHText.altOffer(alt)).font(.callout)
                    Button("Use port 443") { Task { await model.useSSHAlternative() } }
                        .disabled(model.isBusy)
                        .accessibilityIdentifier("sshUse443Button")
                }
            }
            Button("Cancel", role: .cancel) { model.cancelSSH() }
                .accessibilityIdentifier("sshCancelButton")
        } header: {
            Text("SSH: \(pending.info.url)")
        }
    }

    @ViewBuilder
    private var deployKey: some View {
        if pending.publicKey.isEmpty {
            Text("This \(model.device.noun) already holds the deploy key for this URL. Continue to check the host.")
                .font(.callout)
        } else {
            Text("Deploy key for this repo").font(.headline)
            // The PUBLIC key: safe to show and copy.
            Text(pending.publicKey).font(.caption.monospaced()).textSelection(.enabled)
                .accessibilityIdentifier("sshPublicKey")
            Button { SecretPasteboard.copy(pending.publicKey) } label: { Label("Copy public key", systemImage: "doc.on.doc") }
                .accessibilityIdentifier("sshCopyKeyButton")
            Text(SSHText.deployKeyHint).font(.callout)
        }
        Button("I added it: continue") { Task { await model.continueSSH() } }
            .disabled(model.isBusy)
            .accessibilityIdentifier("sshContinueButton")
    }

    @ViewBuilder
    private func hostKey(_ hk: SSHHostKeyInfo) -> some View {
        Text("Host key of \(hk.host)").font(.headline)
        LabeledContent("Type", value: hk.type)
        Text(hk.fingerprint).font(.body.monospaced()).textSelection(.enabled).accessibilityIdentifier("sshFingerprint")
        if hk.changed {
            Text(SSHText.changedRefusal(hk.host)).font(.callout).foregroundStyle(.red)
                .accessibilityIdentifier("sshChanged")
        } else {
            Text(SSHText.hostKeyHint).font(.callout)
            Button("Trust this host key and add") { Task { await model.confirmSSHHostKey() } }
                .disabled(model.isBusy)
                .accessibilityIdentifier("sshTrustButton")
        }
    }
}
