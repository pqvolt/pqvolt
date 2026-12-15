import SwiftUI

/// The environments of one project.
struct EnvsView: View {
    @Environment(AppModel.self) private var model
    let repo: String
    let project: String
    @State private var newEnv = false
    /// Screen tests (Inspection.swift): the New environment sheet is @State.
    let inspection = Inspection<Self>()

    var body: some View {
        List {
            let envs = model.envs[AppModel.envsKey(repo, project)] ?? []
            if envs.isEmpty {
                Text("No environments.").foregroundStyle(.secondary)
            }
            ForEach(envs, id: \.self) { env in
                let ref = EnvRef(repo: repo, project: project, env: env)
                NavigationLink(value: Route.keys(ref)) {
                    HStack {
                        Text(env)
                        Spacer()
                        if model.isUnlocked(ref) {
                            Image(systemName: "lock.open").foregroundStyle(.secondary)
                        }
                    }
                }
                .accessibilityIdentifier("env-\(env)")
            }
            if !envs.isEmpty {
                Section {
                    NavigationLink(value: Route.exportOTP(repo: repo, project: project)) {
                        Label("Export OTP codes", systemImage: "qrcode")
                    }
                    .accessibilityIdentifier("exportOTPLink")
                } footer: {
                    Text("Shows the OTP entries of the environments as QR codes (otpauth-migration, \"1 of N\") for an authenticator app.")
                }
            }
            Section {
                Button {
                    newEnv = true
                } label: {
                    Label("New environment", systemImage: "plus.circle")
                }
                .disabled(model.isBusy)
                .accessibilityIdentifier("newEnvButton")
            }
        }
        .navigationTitle(project.isEmpty ? "Environments" : project)
        .task { await model.loadEnvs(repo, project: project) }
        .onReceive(inspection.notice) { inspection.visit(self, $0) }
        .sheet(isPresented: $newEnv) {
            NewEnvironmentSheet(repo: repo, project: project).environment(model)
        }
    }
}
