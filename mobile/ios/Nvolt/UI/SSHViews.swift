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
            case .hostKeyNotInList(let hk): notInList(hk)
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
    private func notInList(_ hk: SSHHostKeyInfo) -> some View {
        Text("Host key of \(hk.host)").font(.headline)
        LabeledContent("Type", value: hk.type)
        Text(hk.fingerprint).font(.body.monospaced()).textSelection(.enabled).accessibilityIdentifier("sshFingerprint")
        Label(SSHText.notInList(hk.host), systemImage: "exclamationmark.triangle.fill")
            .font(.callout).foregroundStyle(.red).accessibilityIdentifier("sshNotInList")
        Button("Trust this host key (Face ID)") { Task { await model.confirmNotInListHostKey() } }
            .disabled(model.isBusy)
            .accessibilityIdentifier("sshTrustNotListedButton")
    }

    @ViewBuilder
    private func hostKey(_ hk: SSHHostKeyInfo) -> some View {
        Text("Host key of \(hk.host)").font(.headline)
        LabeledContent("Type", value: hk.type)
        Text(hk.fingerprint).font(.body.monospaced()).textSelection(.enabled).accessibilityIdentifier("sshFingerprint")
        if hk.changed {
            Text(SSHText.changedWarning(listed: false, host: hk.host)).font(.callout).foregroundStyle(.red)
                .accessibilityIdentifier("sshChanged")
        } else {
            Text(SSHText.hostKeyHint).font(.callout)
            Button("Trust this host key and add") { Task { await model.confirmSSHHostKey() } }
                .disabled(model.isBusy)
                .accessibilityIdentifier("sshTrustButton")
        }
    }
}

/// The 'Host key changed' screen: a sync or push stopped because the repo's host presented another key. Cancel keeps
/// the old pin (the sync stays stopped); Trust the new key needs Face ID / Touch ID and only then re-pins it.
struct HostKeyChangedSheet: View {
    @Environment(AppModel.self) private var model
    let change: HostKeyChange

    var body: some View {
        let hk = change.info
        NavigationStack {
            List {
                Section {
                    Label(hk.changed ? SSHText.changedWarning(listed: hk.listed, host: hk.host) : SSHText.noLongerListed(hk.host),
                          systemImage: "exclamationmark.triangle.fill")
                        .foregroundStyle(.red).accessibilityIdentifier("hostKeyWarning")
                }
                Section("Host") { Text(hk.host + (hk.port == 22 ? "" : ":\(hk.port)")).accessibilityIdentifier("hostKeyHost") }
                if hk.changed {
                    Section("Pinned key (what this repo trusted)") {
                        Text(hk.pinnedType).font(.caption)
                        Text(hk.pinnedFingerprint).font(.body.monospaced()).textSelection(.enabled)
                            .accessibilityIdentifier("hostKeyOld")
                    }
                }
                Section(hk.changed ? "New key (what the host presents now)" : "The key the host presents (the one pinned)") {
                    Text(hk.type).font(.caption)
                    Text(hk.fingerprint).font(.body.monospaced()).textSelection(.enabled)
                        .accessibilityIdentifier("hostKeyNew")
                }
                Section {
                    Button("Cancel", role: .cancel) { model.cancelHostKeyChange() }
                        .accessibilityIdentifier("hostKeyCancel")
                    Button("Trust this key", role: .destructive) { Task { await model.trustChangedHostKey() } }
                        .disabled(model.isBusy)
                        .accessibilityIdentifier("hostKeyTrust")
                } footer: {
                    Text("Cancel keeps the old key and the sync stays stopped. Trusting asks for Face ID / Touch ID first.")
                }
            }
            .navigationTitle("Host key changed")
            .navigationBarTitleDisplayMode(.inline)
        }
        .interactiveDismissDisabled(model.isBusy)
    }
}

/// Settings > Update release data (K2): user tap only.
struct ReleaseDataSection: View {
    @Environment(AppModel.self) private var model
    @Environment(UpdateModel.self) private var updates

    var body: some View {
        Section {
            Button("Update release data") { Task { await model.fetchReleaseData(channel: updates.channel) } }
                .disabled(model.fetchingReleaseData || model.isBusy)
                .accessibilityIdentifier("updateReleaseDataButton")
            if let s = model.releaseDataStatus {
                Text(s).font(.footnote).accessibilityIdentifier("releaseDataStatus")
            }
        } header: {
            Text("Release data")
        } footer: {
            Text("Fetches pqvolt's signed release data (the SSH host keys of GitHub and GitLab, and the list of icon packs) "
                + "only when you tap. It is verified before it is used.")
        }
    }
}

/// Settings > Icon packs > Get more icon packs (IC3): the signed list, a Download button per pack.
struct MorePacksView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        List {
            if model.downloadablePacks.isEmpty {
                Text("No icon packs are listed. Update the release data in Settings.").foregroundStyle(.secondary)
            }
            ForEach(model.downloadablePacks) { p in
                VStack(alignment: .leading, spacing: 6) {
                    Text(p.name).font(.headline)
                    Text(p.detail).font(.caption).foregroundStyle(.secondary)
                    if let page = p.homepageURL {
                        Link(destination: page) { Label("Homepage", systemImage: "link") }.font(.caption)
                    }
                    HStack {
                        if p.installed > 0 { Text("Installed: version \(p.installed)").font(.caption) }
                        Spacer()
                        if model.downloadingPacks.contains(p.uuid) {
                            ProgressView().accessibilityIdentifier("packDownloading-\(p.uuid)")
                        } else {
                            Button(p.isInstalled ? "Installed" : (p.needsUpdate ? "Update" : "Download")) {
                                Task { await model.downloadIconPack(p) }
                            }
                            .buttonStyle(.bordered)
                            .disabled(p.isInstalled || model.isBusy)
                            .accessibilityIdentifier("downloadPack-\(p.uuid)")
                        }
                    }
                }
            }
        }
        .navigationTitle("More icon packs")
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.loadDownloadablePacks() }
    }
}
