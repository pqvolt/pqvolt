import SwiftUI

/// AP2: the branch of a project vault. Shown on the repo screen; an org vault always uses the default branch.
struct BranchesView: View {
    @Environment(AppModel.self) private var model
    let repo: String
    @State private var info: RepoBranches?
    @State private var target: String?

    var body: some View {
        List {
            if let info {
                if info.kind == "org" {
                    Text(TypedText.orgBranchNote).foregroundStyle(.secondary)
                } else if info.empty {
                    Text("The remote has no branches yet.").foregroundStyle(.secondary)
                }
                Section {
                    ForEach(info.branches, id: \.self) { b in
                        Button {
                            if b != info.current { target = b }
                        } label: {
                            HStack {
                                Text(b).font(.body.monospaced())
                                if b == info.default { Text("default").font(.caption).foregroundStyle(.secondary) }
                                Spacer()
                                if b == info.current { Image(systemName: "checkmark") }
                            }
                        }
                        .buttonStyle(.plain)
                        .disabled(info.kind == "org" || model.isBusy)
                        .accessibilityIdentifier("branch-\(b)")
                    }
                } header: {
                    Text("Branches")
                } footer: {
                    Text("Switching locks this repo's environments and reads the branch's vault (.nvolt). It is refused while "
                         + "this \(model.device.noun) has local changes not pushed, and when the branch has no vault.")
                }
            } else {
                HStack { Spacer(); ProgressView(); Spacer() }
            }
        }
        .navigationTitle("Branch")
        .navigationBarTitleDisplayMode(.inline)
        .task { info = await model.loadBranches(repo) }
        .confirmationDialog("Switch \(repo) to \(target ?? "")? Its environments lock and the vault of that branch is "
                            + "checked like a new one (a rewritten history is reported).",
                            isPresented: Binding(get: { target != nil }, set: { if !$0 { target = nil } }),
                            titleVisibility: .visible) {
            Button("Switch to \(target ?? "")") {
                if let b = target { Task { await model.switchBranch(repo, to: b); info = await model.loadBranches(repo) } }
            }
            .accessibilityIdentifier("switchBranchConfirm")
        }
    }
}

/// The branch picker of an add with several branches (project vaults), in the repo list.
struct BranchChoiceSection: View {
    @Environment(AppModel.self) private var model
    let choice: PendingBranchChoice

    var body: some View {
        Section {
            Picker("Branch", selection: Binding(get: { choice.selected }, set: { model.selectBranch($0) })) {
                ForEach(choice.branches.branches, id: \.self) { b in
                    Text(b == choice.branches.default ? "\(b) (default)" : b).tag(b)
                }
            }
            .accessibilityIdentifier("branchPicker")
            Button("Add on \(choice.selected)") { Task { await model.confirmBranchChoice() } }
                .disabled(model.isBusy)
                .accessibilityIdentifier("addOnBranchButton")
            Button("Cancel", role: .cancel) { model.cancelBranchChoice() }
                .accessibilityIdentifier("cancelBranchButton")
        } header: {
            Text("Which branch of \(choice.url)?")
        } footer: {
            Text(TypedText.orgBranchNote + " pqvolt remembers the branch you used last.")
        }
    }
}
