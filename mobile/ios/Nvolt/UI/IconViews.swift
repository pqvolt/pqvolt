import PhotosUI
import SwiftUI
import UIKit
import UniformTypeIdentifiers

// rc2 IC4 / IC5: custom icons per OTP entry and icon packs. A pack is shown as "Icon pack: name, N icons"
// (never as base64); vault packs are secrets of an environment, device packs stay on this device (Settings).

/// Scales an image to what SetOTPIcon takes: PNG, at most 128 px a side and 16 KB (Go checks both; the app
/// scales first, trying smaller sizes when the PNG is still too big).
enum IconScaler {
    static let maxBytes = 16 * 1024
    static let sides: [CGFloat] = [128, 96, 64, 48]

    /// PNG data of `data`'s image, scaled down (never up) to at most `side` px on its longer side.
    static func png(from data: Data, side: CGFloat) -> Data? {
        guard let image = UIImage(data: data) else { return nil }
        let pixels = image.cgImage.map { CGSize(width: $0.width, height: $0.height) }
            ?? CGSize(width: image.size.width * image.scale, height: image.size.height * image.scale)
        guard pixels.width > 0, pixels.height > 0 else { return nil }
        let ratio = min(1, side / max(pixels.width, pixels.height))
        let target = CGSize(width: max(1, (pixels.width * ratio).rounded(.down)),
                            height: max(1, (pixels.height * ratio).rounded(.down)))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = false
        return UIGraphicsImageRenderer(size: target, format: format).pngData { _ in
            image.draw(in: CGRect(origin: .zero, size: target))
        }
    }

    /// The first size of `sides` whose PNG fits `maxBytes`; nil when the data is no image or nothing fits.
    static func iconPNG(from data: Data) -> Data? {
        for side in sides {
            if let png = png(from: data, side: side), png.count <= maxBytes { return png }
        }
        return nil
    }
}

/// The bytes of a file the user chose to save (Save to Files / Export pack): written as they are.
struct BytesDocument: FileDocument {
    static var readableContentTypes: [UTType] { [.data] }
    static var writableContentTypes: [UTType] { [.data, .zip] }
    var data: Data

    init(data: Data) { self.data = data }

    init(configuration: ReadConfiguration) throws {
        data = configuration.file.regularFileContents ?? Data()
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper { FileWrapper(regularFileWithContents: data) }
}

/// Reads a file the user picked (security-scoped), up to `limit` bytes.
enum PickedFile {
    static func read(_ url: URL, limit: Int) throws -> Data {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0
        if size > limit { throw VaultError("\(url.lastPathComponent) is larger than \(FileText.size(limit)).") }
        return try Data(contentsOf: url)
    }

    /// A secret name suggested for a pack file: ICONS_<FILE NAME>.
    static func packKeyName(_ filename: String) -> String {
        let base = (filename as NSString).deletingPathExtension
        return OTPKeyName.suggest(issuer: base, account: "", prefix: "ICONS_")
    }
}

/// Change icon: pick from an installed pack, choose an own image (Photos or Files), or Reset.
struct ChangeIconSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let ref: EnvRef
    let key: String
    @State private var packs: [IconPackInfo] = []
    @State private var photo: PhotosPickerItem?
    @State private var pickFile = false
    @State private var pickPack = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    if packs.isEmpty {
                        Text("No icon packs installed. Add one below, or in Settings for this device.")
                            .foregroundStyle(.secondary)
                    }
                    ForEach(packs) { p in
                        NavigationLink {
                            PackIconGrid(ref: ref, key: key, pack: p) { dismiss() }
                        } label: {
                            VStack(alignment: .leading) {
                                Text(p.line)
                                Text(p.isDevice ? "on this \(model.device.noun)" : "in this environment (\(p.key))")
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                } header: { Text("Icon packs") }
                Section {
                    PhotosPicker(selection: $photo, matching: .images) {
                        Label("Choose from Photos", systemImage: "photo.on.rectangle")
                    }
                    .accessibilityIdentifier("iconFromPhotos")
                    Button { pickFile = true } label: { Label("Choose from Files", systemImage: "folder") }
                        .accessibilityIdentifier("iconFromFiles")
                } header: { Text("Your own image") } footer: {
                    Text("Scaled to at most 128 px on this \(model.device.noun) before it is saved with the entry.")
                }
                Section {
                    Button { pickPack = true } label: { Label("Add icon pack…", systemImage: "square.and.arrow.down") }
                        .accessibilityIdentifier("addIconPackButton")
                    Button("Reset to the default icon", role: .destructive) {
                        Task { if await model.setOTPIcon(ref, key: key, icon: "", png: nil) { dismiss() } }
                    }
                    .accessibilityIdentifier("resetIconButton")
                }
            }
            .navigationTitle("Change icon")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
            .task { packs = await model.iconPacks(ref) }
            .onChange(of: photo) {
                guard let item = photo else { return }
                photo = nil
                Task {
                    guard let data = try? await item.loadTransferable(type: Data.self) else {
                        model.message = UIMessage(text: "That image could not be read.", kind: .error)
                        return
                    }
                    await useImage(data)
                }
            }
            .fileImporter(isPresented: $pickFile, allowedContentTypes: [.image]) { result in
                switch result {
                case .success(let url):
                    do { let data = try PickedFile.read(url, limit: 20_000_000); Task { await useImage(data) } }
                    catch { model.message = UIMessage(text: error.localizedDescription, kind: .error) }
                case .failure(let e): model.message = UIMessage(text: e.localizedDescription, kind: .error)
                }
            }
            // Own node: two file importers on one view do not both work.
            .background(Color.clear.addIconPackFlow(ref: ref, isPresented: $pickPack, replaceKey: nil) {
                Task { packs = await model.iconPacks(ref) }
            })
        }
    }

    private func useImage(_ data: Data) async {
        guard let png = IconScaler.iconPNG(from: data) else {
            model.message = UIMessage(text: "That image cannot be made small enough for an icon (PNG, at most 128 px, 16 KB).",
                                      kind: .error)
            return
        }
        if await model.setOTPIcon(ref, key: key, icon: "", png: png) { dismiss() }
    }
}

/// The icons of one pack; a tap saves the icon= reference with the entry.
struct PackIconGrid: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    let key: String
    let pack: IconPackInfo
    let done: () -> Void
    @State private var icons: [IconPackIcon] = []
    @State private var filter = ""

    var body: some View {
        let shown = filter.isEmpty ? icons : icons.filter {
            $0.name.localizedCaseInsensitiveContains(filter) || $0.issuers.contains { i in i.localizedCaseInsensitiveContains(filter) }
        }
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 72), spacing: 12)], spacing: 12) {
                ForEach(shown) { icon in
                    Button {
                        let r = icon.ref(uuid: pack.uuid)
                        Task { if await model.setOTPIcon(ref, key: key, icon: r, png: nil) { done() } }
                    } label: {
                        VStack(spacing: 4) {
                            PackIconCell(ref: ref, iconRef: icon.ref(uuid: pack.uuid), fallback: icon.name)
                            Text(icon.name.isEmpty ? icon.filename : icon.name).font(.caption2).lineLimit(1)
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("packIcon-\(icon.filename)")
                }
            }
            .padding()
        }
        .searchable(text: $filter, prompt: "Filter icons")
        .navigationTitle(pack.name)
        .navigationBarTitleDisplayMode(.inline)
        .task { icons = await model.iconPackIcons(ref, uuid: pack.uuid) }
    }
}

/// One grid cell, loaded when it scrolls into view; the letter when the icon cannot be drawn.
struct PackIconCell: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    let iconRef: String
    let fallback: String
    @State private var png: Data?

    var body: some View {
        OTPIconView(icon: png.map { OTPIconData(source: "icon", png: $0, letter: "") }, fallback: fallback, side: 56)
            .task(id: iconRef) { png = await model.iconPNG(ref, ref: iconRef) }
    }
}

/// Add icon pack (ZIP from Files; asks for the secret name) or Replace one (`replaceKey`).
private struct AddIconPackFlow: ViewModifier {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    @Binding var isPresented: Bool
    let replaceKey: String?
    let done: () -> Void
    @State private var zip: (name: String, data: Data)?
    @State private var askKey = false
    @State private var keyName = ""

    func body(content: Content) -> some View {
        content
            .fileImporter(isPresented: $isPresented, allowedContentTypes: [.zip]) { result in
                switch result {
                case .success(let url):
                    do {
                        let data = try PickedFile.read(url, limit: 10_000_000)
                        if let replaceKey {
                            Task { if await model.addIconPack(ref, key: replaceKey, zip: data, replace: true) { done() } }
                        } else {
                            zip = (url.lastPathComponent, data)
                            keyName = PickedFile.packKeyName(url.lastPathComponent)
                            askKey = true
                        }
                    } catch {
                        model.message = UIMessage(text: error.localizedDescription, kind: .error)
                    }
                case .failure(let e): model.message = UIMessage(text: e.localizedDescription, kind: .error)
                }
            }
            .alert("Name of the icon pack secret", isPresented: $askKey) {
                TextField("KEY_NAME", text: $keyName)
                    .textInputAutocapitalization(.characters)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("iconPackKeyField")
                Button("Add") {
                    guard let zip else { return }
                    let k = keyName.trimmingCharacters(in: .whitespaces)
                    self.zip = nil
                    Task { if await model.addIconPack(ref, key: k, zip: zip.data, replace: false) { done() } }
                }
                Button("Cancel", role: .cancel) { zip = nil }
            } message: {
                Text("Saved in this environment like any secret; Push shares it with the machines that can read it (10 MB at most).")
            }
    }
}

extension View {
    func addIconPackFlow(ref: EnvRef, isPresented: Binding<Bool>, replaceKey: String?,
                         done: @escaping () -> Void) -> some View {
        modifier(AddIconPackFlow(ref: ref, isPresented: isPresented, replaceKey: replaceKey, done: done))
    }
}

/// The environment's icon packs: "Icon pack: name, N icons" with Replace / Remove / Export, and Add.
struct IconPacksView: View {
    @Environment(AppModel.self) private var model
    let ref: EnvRef
    @State private var packs: [IconPackInfo] = []
    @State private var addPack = false
    @State private var replacing: String?
    @State private var confirmRemove: IconPackInfo?
    @State private var exporting: (name: String, data: Data)?

    var body: some View {
        List {
            Section { LockRow(ref: ref) }
            Section {
                let vault = packs.filter { !$0.isDevice }
                if vault.isEmpty { Text("No icon packs in this environment.").foregroundStyle(.secondary) }
                ForEach(vault) { p in
                    VStack(alignment: .leading, spacing: 6) {
                        Text(p.line).accessibilityIdentifier("iconPack-\(p.key)")
                        Text(p.error.isEmpty ? "\(p.key), \(FileText.size(p.size))" : p.error)
                            .font(.caption).foregroundStyle(p.error.isEmpty ? Color.secondary : Color.orange)
                        HStack {
                            Button("Replace") { replacing = p.key; addPack = true }
                                .accessibilityIdentifier("replacePack-\(p.key)")
                            Button("Export") {
                                Task {
                                    if let data = await model.secretBytes(ref, key: p.key) {
                                        exporting = ((p.name.isEmpty ? p.key : p.name) + ".zip", data)
                                    }
                                }
                            }
                            .accessibilityIdentifier("exportPack-\(p.key)")
                            Spacer()
                            Button("Remove", role: .destructive) { confirmRemove = p }
                                .accessibilityIdentifier("removePack-\(p.key)")
                        }
                        .buttonStyle(.bordered)
                    }
                }
                Button { replacing = nil; addPack = true } label: { Label("Add icon pack…", systemImage: "plus.circle") }
                    .accessibilityIdentifier("addIconPackButton")
            } header: { Text("In this environment") } footer: {
                Text("A pack is a ZIP of icons kept as a secret: every machine with access to the environment sees "
                     + "it after Push. Replace and Remove stay on this \(model.device.noun) until Push.")
            }
            let device = packs.filter(\.isDevice)
            if !device.isEmpty {
                Section("On this \(model.device.noun) (Settings)") {
                    ForEach(device) { Text($0.line) }
                }
            }
        }
        .navigationTitle("Icon packs")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: "\(model.iconRevision)-\(model.isUnlocked(ref))") {
            packs = model.isUnlocked(ref) ? await model.iconPacks(ref) : []
        }
        .background(Color.clear.addIconPackFlow(ref: ref, isPresented: $addPack, replaceKey: replacing) {})
        .confirmationDialog("Remove the icon pack \(confirmRemove?.name ?? "")? Push publishes the removal. Entries "
                            + "that use its icons show their letter again.",
                            isPresented: Binding(get: { confirmRemove != nil }, set: { if !$0 { confirmRemove = nil } }),
                            titleVisibility: .visible) {
            Button("Remove", role: .destructive) {
                if let p = confirmRemove { Task { await model.removeIconPack(ref, key: p.key) } }
            }
        }
        .fileExporter(isPresented: Binding(get: { exporting != nil }, set: { if !$0 { exporting = nil } }),
                      document: BytesDocument(data: exporting?.data ?? Data()), contentType: .zip,
                      defaultFilename: exporting?.name ?? "icons.zip") { result in
            if case .success = result { model.reportSaved("the icon pack") }
            exporting = nil
        }
        .onChange(of: model.privacyEpoch) { exporting = nil }
    }
}

/// Settings > Icon packs: packs kept on this device only (not in any vault), for every entry of every repo.
struct DeviceIconPacksSection: View {
    @Environment(AppModel.self) private var model
    @State private var pick = false

    var body: some View {
        Section {
            if model.deviceIconPacks.isEmpty {
                Text("No icon packs on this \(model.device.noun).").foregroundStyle(.secondary)
            }
            ForEach(model.deviceIconPacks) { p in
                HStack {
                    Text(p.line)
                    Spacer()
                    Button("Remove", role: .destructive) { Task { await model.removeDeviceIconPack(p) } }
                        .disabled(model.isBusy)
                        .accessibilityIdentifier("removeDevicePack-\(p.uuid)")
                }
            }
            Button { pick = true } label: { Label("Add icon pack…", systemImage: "square.and.arrow.down") }
                .disabled(model.isBusy)
                .accessibilityIdentifier("addDevicePackButton")
            NavigationLink(value: Route.morePacks) { Label("Get more icon packs", systemImage: "arrow.down.circle") }
                .accessibilityIdentifier("morePacksLink")
        } header: {
            Text("Icon packs")
        } footer: {
            Text("A ZIP of icons from Files (20 MB at most), kept on this \(model.device.noun) only: it is not added to "
                 + "any vault. An entry's icon is looked up in its environment's packs first, then here.")
        }
        .task { await model.loadDeviceIconPacks() }
        .fileImporter(isPresented: $pick, allowedContentTypes: [.zip]) { result in
            switch result {
            case .success(let url):
                do {
                    let data = try PickedFile.read(url, limit: 20_000_000)
                    Task { await model.importDeviceIconPack(data) }
                } catch {
                    model.message = UIMessage(text: error.localizedDescription, kind: .error)
                }
            case .failure(let e): model.message = UIMessage(text: e.localizedDescription, kind: .error)
            }
        }
    }
}
