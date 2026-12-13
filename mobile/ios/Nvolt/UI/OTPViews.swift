import AVFoundation
import SwiftUI
import UIKit

// rc2 O9: OTP entries. A row shows issuer/account, the current code and a countdown ring; tap = Copy.
// The seed never appears in a list or a log: Reveal seed and Show as QR sit behind the unlock, and the
// QR is drawn with the same screenshot protection as the token QR (RepoQRView).

/// One OTP entry in the key list.
struct OTPRow: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    let type: SecretTypeInfo

    @State private var entry: OTPCodeInfo?
    @State private var fetchedAt = Date()
    @State private var problem: String?
    @State private var icon: OTPIconData?
    @State private var changeIcon = false
    @State private var confirmDelete = false

    private var title: String { entry?.title ?? (type.label.isEmpty ? type.key : type.label) }

    private var revealedSeed: String? {
        guard let r = model.revealed, r.ref == ref, r.key == type.key else { return nil }
        return r.value
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 12) {
                OTPIconView(icon: icon, fallback: title)
                Button {
                    if let entry { model.copyOTPCode(entry.code, title: entry.title) }
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title).font(.subheadline.bold())
                        if let sub = entry?.subtitle, !sub.isEmpty {
                            Text(sub).font(.caption).foregroundStyle(.secondary)
                        }
                        if let entry {
                            Text(OTPDisplay.grouped(entry.code, steam: entry.steam))
                                .font(.title2.monospacedDigit().bold())
                                .accessibilityIdentifier("otpCode-\(type.key)")
                        } else if let problem {
                            Text(problem).font(.caption).foregroundStyle(.orange)
                                .accessibilityIdentifier("otpError-\(type.key)")
                        } else {
                            Text("······").font(.title2)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(entry == nil)
                .accessibilityLabel("\(title), tap to copy the code")
                .accessibilityIdentifier("otpRow-\(type.key)")
                if let entry {
                    CountdownRing(entry: entry, fetchedAt: fetchedAt)
                }
                Menu {
                    Button("Copy code", systemImage: "doc.on.doc") {
                        if let entry { model.copyOTPCode(entry.code, title: entry.title) }
                    }
                    Button("Reveal seed", systemImage: "eye") { Task { await model.revealOTPSeed(ref, key: type.key) } }
                    Button("Reveal full link", systemImage: "link") { Task { await model.revealOTPURI(ref, key: type.key) } }
                    NavigationLink(value: Route.otpQR(ref, key: type.key)) {
                        Label("Show as QR", systemImage: "qrcode")
                    }
                    Button("Change icon…", systemImage: "photo") { changeIcon = true }
                    Button("Delete", systemImage: "trash", role: .destructive) { confirmDelete = true }
                } label: {
                    Image(systemName: "ellipsis.circle").font(.title3).padding(6).contentShape(Rectangle())
                }
                .accessibilityLabel("Actions for \(title)")
                .accessibilityIdentifier("otpMenu-\(type.key)")
            }
            if let seed = revealedSeed {
                VStack(alignment: .leading, spacing: 6) {
                    Text(seed).font(.body.monospaced()).privacySensitive().accessibilityIdentifier("otpSeed-\(type.key)")
                    HStack {
                        Button(seed.hasPrefix("otpauth://") ? "Copy link" : "Copy seed") {
                            SecretPasteboard.copy(seed)
                            model.message = UIMessage(
                                text: "Copied the secret of \(title). The clipboard clears in \(Int(SecretPasteboard.seconds)) s.",
                                kind: .info)
                        }
                        Spacer()
                        Button("Hide") { model.hide() }.accessibilityIdentifier("otpHideSeed-\(type.key)")
                    }
                    .buttonStyle(.bordered)
                    Text(TypedText.seedWarning).font(.caption).foregroundStyle(.orange)
                }
                .task(id: seed) {
                    try? await Task.sleep(for: .seconds(SecretView.revealSeconds))
                    if !Task.isCancelled { model.hide() }
                }
            }
        }
        .task(id: type.key) { await refreshLoop() }
        .task(id: "\(type.key)#\(model.iconRevision)") { icon = try? await model.otpIcon(ref, key: type.key) }
        .sheet(isPresented: $changeIcon) { ChangeIconSheet(ref: ref, key: type.key).environment(model) }
        .confirmationDialog("Delete \(title) (\(type.key))? Push publishes the deletion.", isPresented: $confirmDelete,
                            titleVisibility: .visible) {
            Button("Delete", role: .destructive) { Task { await model.delete(ref, key: type.key) } }
        }
    }

    /// The code once, then again at every period boundary (the ring counts the seconds in between).
    private func refreshLoop() async {
        while !Task.isCancelled {
            do {
                let e = try await model.otpCode(ref, key: type.key)
                entry = e
                fetchedAt = Date()
                problem = nil
                try await Task.sleep(for: .milliseconds(max(1, e.secondsLeft) * 1000 + 150))
            } catch is CancellationError {
                return
            } catch {
                problem = error.localizedDescription
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }
}

/// The countdown: a ring that empties over the period, with the seconds left inside.
struct CountdownRing: View {
    let entry: OTPCodeInfo
    let fetchedAt: Date

    var body: some View {
        TimelineView(.periodic(from: fetchedAt, by: 1)) { ctx in
            let elapsed = ctx.date.timeIntervalSince(fetchedAt)
            let low = OTPDisplay.remaining(entry, elapsed: elapsed) <= 5
            ZStack {
                Circle().stroke(Color.secondary.opacity(0.25), lineWidth: 3)
                Circle()
                    .trim(from: 0, to: OTPDisplay.fraction(entry, elapsed: elapsed))
                    .stroke(low ? Color.orange : Color.accentColor, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                Text(OTPDisplay.secondsText(entry, elapsed: elapsed)).font(.caption2.monospacedDigit())
            }
            .frame(width: 32, height: 32)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(OTPDisplay.secondsText(entry, elapsed: elapsed)) seconds left")
        }
    }
}

/// The entry's icon (OTPIconFor): an image / pack icon, else the first letter.
struct OTPIconView: View {
    let icon: OTPIconData?
    let fallback: String
    var side: CGFloat = 40

    var body: some View {
        Group {
            if let png = icon?.png, let image = UIImage(data: png) {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                let letter = icon?.letter.isEmpty == false ? icon!.letter : String(fallback.first ?? "?").uppercased()
                ZStack {
                    Circle().fill(Color.accentColor.opacity(0.2))
                    Text(letter).font(.headline).foregroundStyle(Color.accentColor)
                }
            }
        }
        .frame(width: side, height: side)
        .clipShape(RoundedRectangle(cornerRadius: side / 5))
        .accessibilityHidden(true)
    }
}

// MARK: - QR drawing with screenshot protection

/// A QR code that holds a seed: drawn only inside the screenshot-hidden layer, never while the screen is
/// recorded or mirrored, never where the layer is not available (as the token QR of Show QR).
struct ProtectedQR: View {
    let text: String
    @Environment(\.isSceneCaptured) private var captured

    static let noHidingText = "This iOS version does not let pqvolt keep the code out of screenshots, so the code is "
        + "not shown."

    var body: some View {
        let state = RepoQRView.codeState(withToken: true, captured: captured,
                                         hidingAvailable: ScreenshotHidden<EmptyView>.isAvailable)
        Group {
            switch state {
            case .refusedCaptured:
                Text(TypedText.capturedHidden).multilineTextAlignment(.center).foregroundStyle(.secondary)
            case .refusedNoHiding:
                Label(Self.noHidingText, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red)
            default:
                if let image = RepoQRView.image(text) {
                    ScreenshotHidden {
                        Image(uiImage: image).interpolation(.none).resizable().scaledToFit().padding(12).background(Color.white)
                    }
                } else {
                    Text("The QR code could not be drawn.")
                }
            }
        }
        .frame(width: 280, height: 280)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state == .refusedNoHiding ? Self.noHidingText : "QR code")
        // Never the content: VoiceOver would read the seed aloud.
        .accessibilityValue(state == .hidden ? "seed" : "not shown")
        .accessibilityIdentifier("otpQRCode")
    }
}

/// Show as QR of one entry.
struct OTPQRView: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    let key: String

    var body: some View {
        List {
            Section {
                if let share = model.otpShare, share.ref == ref, share.key == key {
                    HStack { Spacer(); ProtectedQR(text: share.uri); Spacer() }
                } else {
                    HStack { Spacer(); ProgressView(); Spacer() }
                }
                Text(TypedText.qrWarning).font(.callout).foregroundStyle(.red).accessibilityIdentifier("otpQRWarning")
            } footer: {
                Text("Scan it with an authenticator app on another device. The icon is not part of the code.")
            }
        }
        .navigationTitle(key)
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.loadOTPShare(ref, key: key) }
    }
}

// MARK: - Camera sheet

/// A camera sheet that delivers the first QR code it reads (the test seam of `fakeScanResult` as in the
/// onboarding scanner).
struct QRScanSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let prompt: String
    let onCode: (String) -> Void
    @State private var access: CameraAccess = .checking

    var body: some View {
        NavigationStack {
            Group {
                if let fake = model.fakeScanResult {
                    Button("Deliver test QR code") { deliver(fake) }.accessibilityIdentifier("fakeOTPScanDeliver")
                } else {
                    switch access {
                    case .checking: ProgressView()
                    case .granted:
                        QRCameraView { deliver($0) }
                            .ignoresSafeArea(edges: .bottom)
                            .overlay(alignment: .bottom) {
                                Text(prompt).padding(8)
                                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 8)).padding()
                            }
                    case .denied:
                        ContentUnavailableView("No camera access", systemImage: "camera.fill",
                                               description: Text("Allow the camera for pqvolt in Settings > Privacy & Security > Camera, or paste the text instead."))
                    case .unavailable:
                        ContentUnavailableView("No camera", systemImage: "camera.fill",
                                               description: Text("This device has no camera that can scan: paste the text instead."))
                    }
                }
            }
            .navigationTitle("Scan QR code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
            .task {
                guard model.fakeScanResult == nil else { return }
                access = await CameraAccess.request()
            }
        }
    }

    private func deliver(_ text: String) {
        dismiss()
        onCode(text)
    }
}

// MARK: - Add OTP

/// Add an OTP entry: scan an otpauth:// QR or paste the URI, check what it holds (no seed shown), choose the key
/// name, add. The URI is a secret: its field has every protection of the value field.
struct AddOTPView: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    @State private var uri = ""
    @State private var preview: OTPPreview?
    @State private var keyName = ""
    @State private var replace = false
    @State private var scanning = false

    var body: some View {
        Form {
            Section {
                Button { scanning = true } label: { Label("Scan QR", systemImage: "qrcode.viewfinder") }
                    .accessibilityIdentifier("scanOTPButton")
                // A secret (the URI holds the seed): the value field's options.
                // scripts/check-secret-fields.sh checks these stay.
                TextField("otpauth://totp/…", text: $uri, axis: .vertical)
                    .font(.body.monospaced())
                    .lineLimit(2...6)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
                    .keyboardType(.asciiCapable)
                    .textContentType(nil)
                    .writingToolsBehavior(.disabled)
                    .privacySensitive()
                    .accessibilityIdentifier("otpURIField")
                Button("Check") { check() }
                    .disabled(uri.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.isBusy)
                    .accessibilityIdentifier("checkOTPButton")
            } header: {
                Text("Scan or paste an otpauth:// link")
            } footer: {
                Text("Nothing is stored until you confirm what it holds. To add many at once (an authenticator export or an Aegis backup), use Import.")
            }
            if let p = preview {
                Section("It holds") {
                    LabeledContent("Issuer", value: p.issuer.isEmpty ? "(none)" : p.issuer)
                    LabeledContent("Account", value: p.account.isEmpty ? "(none)" : p.account)
                    LabeledContent("Type", value: p.detail)
                    if !p.icon.isEmpty || p.hasImage {
                        LabeledContent("Icon", value: p.hasImage ? "own image" : p.icon)
                    }
                    if !p.ignored.isEmpty {
                        Text("Not used: \(p.ignored.joined(separator: ", "))").font(.caption).foregroundStyle(.secondary)
                    }
                }
                Section {
                    TextField("KEY_NAME", text: $keyName)
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("otpKeyField")
                    Toggle("Replace it if it exists", isOn: $replace).accessibilityIdentifier("otpReplaceToggle")
                    if (model.keys[ref] ?? []).contains(keyName), !replace {
                        Text("\(keyName) exists already: pick another name or turn Replace on.")
                            .font(.caption).foregroundStyle(.orange)
                    }
                    Button("Add") { add() }
                        .disabled(keyName.trimmingCharacters(in: .whitespaces).isEmpty || model.isBusy)
                        .accessibilityIdentifier("addOTPButton")
                } header: {
                    Text("Key name")
                } footer: {
                    Text("Saved on this \(model.device.noun) only; Push publishes it.")
                }
            }
        }
        .navigationTitle("Add OTP")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: uri) { preview = nil }
        .onChange(of: model.privacyEpoch) { uri = ""; preview = nil }
        .sheet(isPresented: $scanning) {
            QRScanSheet(prompt: "Point the camera at the QR code of the account (an otpauth:// code).") { text in
                uri = text
                check()
            }
            .environment(model)
        }
    }

    private func check() {
        let u = uri
        Task {
            guard let p = await model.previewOTPURI(u) else { return }
            preview = p
            keyName = OTPKeyName.suggest(issuer: p.issuer, account: p.account)
            replace = false
        }
    }

    private func add() {
        let (u, k, r) = (uri, keyName.trimmingCharacters(in: .whitespaces), replace)
        Task { if await model.addOTP(ref, key: k, uri: u, replace: r) { uri = "" } }
    }
}

// MARK: - Import

/// Import OTP entries from pasted text: otpauth-migration:// links (an authenticator's export), otpauth://
/// lines or an unencrypted Aegis JSON. Check lists the key names, then Import stores them locally.
struct ImportOTPView: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    @State private var text = ""
    @State private var prefix = "OTP_"
    @State private var preview: OTPImportPreview?
    @State private var scanning = false

    var body: some View {
        Form {
            Section {
                Button { scanning = true } label: { Label("Scan QR", systemImage: "qrcode.viewfinder") }
                    .accessibilityIdentifier("scanImportOTPButton")
                TextField("otpauth-migration://… or Aegis JSON", text: $text, axis: .vertical)
                    .font(.body.monospaced())
                    .lineLimit(6...14)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
                    .keyboardType(.asciiCapable)
                    .textContentType(nil)
                    .writingToolsBehavior(.disabled)
                    .privacySensitive()
                    .accessibilityIdentifier("otpImportField")
                TextField("Key name prefix", text: $prefix)
                    .font(.body.monospaced())
                    .textInputAutocapitalization(.characters)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("otpPrefixField")
                Button("Check") {
                    let (t, p) = (text, prefix)
                    Task { preview = await model.previewOTPImport(t, prefix: p) }
                }
                .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.isBusy)
                .accessibilityIdentifier("checkOTPImportButton")
            } header: {
                Text("Paste the export")
            } footer: {
                Text("Google Authenticator and others export otpauth-migration:// links (as text or a QR code). An Aegis "
                     + "backup must be the unencrypted JSON. Entries that already exist are kept, never replaced.")
            }
            if let preview {
                Section("Entries") {
                    ForEach(preview.entries) { e in
                        VStack(alignment: .leading) {
                            Text(e.error.isEmpty ? e.key : e.name).font(.body.monospaced())
                            if e.error.isEmpty {
                                Text(e.name).font(.caption).foregroundStyle(.secondary)
                            } else {
                                Text(e.error).font(.caption).foregroundStyle(.orange)
                            }
                        }
                    }
                    ForEach(preview.warnings, id: \.self) { Text($0).font(.caption).foregroundStyle(.orange) }
                    Button("Import \(preview.importable.count) OTP \(preview.importable.count == 1 ? "entry" : "entries")") {
                        let (t, p) = (text, prefix)
                        Task { if await model.importOTP(ref, text: t, prefix: p) { text = "" } }
                    }
                    .disabled(preview.importable.isEmpty || model.isBusy)
                    .accessibilityIdentifier("importOTPButton")
                }
            }
        }
        .navigationTitle("Import OTP")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: text) { preview = nil }
        .onChange(of: prefix) { preview = nil }
        .onChange(of: model.privacyEpoch) { text = ""; preview = nil }
        .sheet(isPresented: $scanning) {
            QRScanSheet(prompt: "Point the camera at an export QR code (otpauth-migration://). Scan each code in turn.") { code in
                text = text.isEmpty ? code : text + "\n" + code
            }
            .environment(model)
        }
    }
}

// MARK: - Export

/// Export OTP codes of a project's environments as migration QR codes "1 of N": choose the environments, check
/// (entries, QR codes, and what is left out by name), confirm, then the codes. Same unlock as Reveal.
struct ExportOTPView: View {
    @Environment(AppModel.self) private var model
    let repo: String
    let project: String
    @State private var chosen: Set<String> = []
    @State private var preview: OTPExportInfo?
    @State private var page = 0
    @State private var initialised = false

    private var envs: [String] { model.envs[AppModel.envsKey(repo, project)] ?? [] }

    var body: some View {
        List {
            if let shown = model.otpExportShown, shown.repo == repo, shown.project == project {
                shownSection(shown.info)
            } else {
                chooseSection
                if let preview { previewSection(preview) }
            }
        }
        .navigationTitle("Export OTP codes")
        .navigationBarTitleDisplayMode(.inline)
        .task {
            await model.loadEnvs(repo, project: project)
            if !initialised { chosen = Set(envs); initialised = true }
        }
        .onChange(of: chosen) { preview = nil }
        .onChange(of: model.privacyEpoch) { preview = nil }
    }

    private var chooseSection: some View {
        Section {
            ForEach(envs, id: \.self) { env in
                Toggle(env, isOn: Binding(get: { chosen.contains(env) },
                                          set: { on in if on { chosen.insert(env) } else { chosen.remove(env) } }))
                    .accessibilityIdentifier("exportEnv-\(env)")
            }
            Button("Check") {
                let list = envs.filter { chosen.contains($0) }
                Task { preview = await model.previewOTPExport(repo: repo, project: project, environments: list) }
            }
            .disabled(chosen.isEmpty || model.isBusy)
            .accessibilityIdentifier("checkOTPExportButton")
        } header: {
            Text("Environments")
        } footer: {
            Text("Each environment that is locked asks for Face ID. Nothing is shown before you confirm.")
        }
    }

    @ViewBuilder
    private func previewSection(_ p: OTPExportInfo) -> some View {
        Section("This export") {
            Text("\(p.count) OTP \(p.count == 1 ? "entry" : "entries") from \(p.environments.joined(separator: ", ")) "
                 + "in \(p.qrCodes) QR \(p.qrCodes == 1 ? "code" : "codes").")
                .accessibilityIdentifier("otpExportSummary")
            if !p.leftOut.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Left out (the format cannot carry them):").font(.caption.bold())
                    ForEach(p.leftOut) { Text("\($0.label): \($0.reason)").font(.caption) }
                }
                .foregroundStyle(.orange)
                .accessibilityIdentifier("otpExportLeftOut")
            }
            if !p.skippedEnvironments.isEmpty {
                Text("Skipped (not unlocked): \(p.skippedEnvironments.joined(separator: ", "))")
                    .font(.caption).foregroundStyle(.orange)
            }
            if !p.notOTP.isEmpty {
                Text("Not OTP entries, not exported: \(p.notOTP.joined(separator: ", "))")
                    .font(.caption).foregroundStyle(.secondary)
            }
            Text("The QR codes hold the seeds. Anyone who photographs them can generate your codes.")
                .font(.callout).foregroundStyle(.red)
            Button("Show \(p.qrCodes) QR \(p.qrCodes == 1 ? "code" : "codes")") {
                let list = p.environments
                Task { await model.exportOTP(repo: repo, project: project, environments: list) }
            }
            .disabled(p.count == 0 || model.isBusy)
            .accessibilityIdentifier("exportOTPButton")
        }
    }

    @ViewBuilder
    private func shownSection(_ info: OTPExportInfo) -> some View {
        Section {
            TabView(selection: $page) {
                ForEach(Array(info.uris.enumerated()), id: \.offset) { i, uri in
                    VStack(spacing: 8) {
                        Text(info.pageTitle(i)).font(.headline).accessibilityIdentifier("otpExportPage-\(i)")
                        ProtectedQR(text: uri)
                    }
                    .tag(i)
                }
            }
            .tabViewStyle(.page)
            .frame(height: 360)
            Text(TypedText.qrWarning).font(.callout).foregroundStyle(.red)
            Button("Done") { model.clearOTPExport() }.accessibilityIdentifier("otpExportDone")
        } footer: {
            Text("Scan every code, in order, with the authenticator you import into.")
        }
    }
}
