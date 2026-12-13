import Foundation
import NvoltCore

// rc2 typed secrets (pkg/mobile typed.go, otp.go, iconpack.go, branch.go): the app-side shapes of
// Go's JSON. None of them holds a seed or file content except where named (`OTPExportInfo.uris`,
// `Data` of a file / icon pack).

/// ListSecretTypes entry. `type`: plain, otp, iconpack, file, unknown; "" with `error` when the
/// secret does not decrypt or verify.
struct SecretTypeInfo: Decodable, Equatable, Sendable, Identifiable {
    let key: String
    let type: String
    /// An OTP entry's "Issuer (Account)"; an icon pack's name.
    let label: String
    /// A file's stored name.
    let name: String
    /// A file's size (or an icon pack's ZIP size) in bytes.
    let size: Int
    let error: String
    var id: String { key }

    init(key: String, type: String, label: String = "", name: String = "", size: Int = 0, error: String = "") {
        self.key = key
        self.type = type
        self.label = label
        self.name = name
        self.size = size
        self.error = error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        size = try c.decodeIfPresent(Int.self, forKey: .size) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error) ?? ""
    }

    enum CodingKeys: String, CodingKey { case key, type, label, name, size, error }

    var isOTP: Bool { type == "otp" }
    var isFile: Bool { type == "file" }
    var isIconPack: Bool { type == "iconpack" }
    /// A pqvolt value this build does not know ("update pqvolt").
    var isUnknown: Bool { type == "unknown" }
    /// Never shown as text: Reveal and Edit do not apply.
    var isTyped: Bool { isOTP || isFile || isIconPack || isUnknown }
}

/// "File: name, 12 KB" (F1); never a text view.
enum FileText {
    static func size(_ bytes: Int) -> String {
        ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
    }

    static func line(name: String, size: Int) -> String {
        "File: \(name.isEmpty ? "(unnamed)" : name), \(Self.size(size))"
    }

    static func packLine(name: String, icons: Int) -> String {
        "Icon pack: \(name.isEmpty ? "(unnamed)" : name), \(icons) \(icons == 1 ? "icon" : "icons")"
    }
}

/// OTPCode: one entry's current code (never the seed).
struct OTPCodeInfo: Equatable, Sendable {
    let issuer: String
    let account: String
    let name: String
    let algorithm: String
    let digits: Int
    let period: Int
    let steam: Bool
    let icon: String
    let hasImage: Bool
    let code: String
    let secondsLeft: Int

    init(issuer: String = "", account: String = "", name: String = "", algorithm: String = "SHA1", digits: Int = 6,
         period: Int = 30, steam: Bool = false, icon: String = "", hasImage: Bool = false, code: String,
         secondsLeft: Int) {
        self.issuer = issuer
        self.account = account
        self.name = name
        self.algorithm = algorithm
        self.digits = digits
        self.period = period
        self.steam = steam
        self.icon = icon
        self.hasImage = hasImage
        self.code = code
        self.secondsLeft = secondsLeft
    }

    init(_ e: MobileOTPEntry) {
        self.init(issuer: e.issuer, account: e.account, name: e.name, algorithm: e.algorithm, digits: e.digits,
                  period: e.period, steam: e.steam, icon: e.icon, hasImage: e.hasImage, code: e.code,
                  secondsLeft: e.secondsLeft)
    }

    /// The row's title: the issuer, else the entry name.
    var title: String { issuer.isEmpty ? (name.isEmpty ? account : name) : issuer }
    /// The row's second line: the account (nothing when it is the title already).
    var subtitle: String { account == title ? "" : account }
}

/// OTP row clock and code layout: pure, unit-tested.
enum OTPDisplay {
    /// Seconds left `elapsed` seconds after `entry` was fetched (never below 0).
    static func remaining(_ entry: OTPCodeInfo, elapsed: Double) -> Double {
        max(0, Double(entry.secondsLeft) - elapsed)
    }

    /// The code has reached its period boundary: fetch the next one.
    static func expired(_ entry: OTPCodeInfo, elapsed: Double) -> Bool {
        remaining(entry, elapsed: elapsed) <= 0
    }

    /// 0...1, the countdown ring's filled part.
    static func fraction(_ entry: OTPCodeInfo, elapsed: Double) -> Double {
        guard entry.period > 0 else { return 0 }
        return min(1, remaining(entry, elapsed: elapsed) / Double(entry.period))
    }

    /// "123 456" for 6 digits, "1234 5678" for 8, "123 45" otherwise; Steam codes are letters, kept as is.
    static func grouped(_ code: String, steam: Bool) -> String {
        guard !steam, code.count >= 4 else { return code }
        let half = (code.count + 1) / 2
        return String(code.prefix(half)) + " " + String(code.dropFirst(half))
    }

    /// The seconds shown in the ring, rounded up while any time is left.
    static func secondsText(_ entry: OTPCodeInfo, elapsed: Double) -> String {
        String(Int(remaining(entry, elapsed: elapsed).rounded(.up)))
    }
}

/// OTPIconFor: what the row draws: "image" / "icon" (PNG), "issuer" (PNG), "letter" (draw `letter`).
struct OTPIconData: Equatable, Sendable {
    let source: String
    let png: Data?
    let letter: String

    init(source: String, png: Data?, letter: String) {
        self.source = source
        self.png = png
        self.letter = letter
    }

    init(_ i: MobileOTPIcon) { self.init(source: i.source, png: i.png, letter: i.letter) }
}

/// PreviewOTPURI / AddOTP: what the URI holds, no seed.
struct OTPPreview: Decodable, Equatable, Sendable {
    let key: String
    let name: String
    let issuer: String
    let account: String
    let algorithm: String
    let digits: Int
    let period: Int
    let steam: Bool
    let icon: String
    let hasImage: Bool
    /// Parameters the app does not use (shown, never applied).
    let ignored: [String]

    enum CodingKeys: String, CodingKey {
        case key, name, issuer, account, algorithm, digits, period, steam, icon, ignored
        case hasImage = "has_image"
    }

    init(key: String = "", name: String, issuer: String = "", account: String = "", algorithm: String = "SHA1",
         digits: Int = 6, period: Int = 30, steam: Bool = false, icon: String = "", hasImage: Bool = false,
         ignored: [String] = []) {
        self.key = key
        self.name = name
        self.issuer = issuer
        self.account = account
        self.algorithm = algorithm
        self.digits = digits
        self.period = period
        self.steam = steam
        self.icon = icon
        self.hasImage = hasImage
        self.ignored = ignored
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        issuer = try c.decodeIfPresent(String.self, forKey: .issuer) ?? ""
        account = try c.decodeIfPresent(String.self, forKey: .account) ?? ""
        algorithm = try c.decodeIfPresent(String.self, forKey: .algorithm) ?? ""
        digits = try c.decodeIfPresent(Int.self, forKey: .digits) ?? 6
        period = try c.decodeIfPresent(Int.self, forKey: .period) ?? 30
        steam = try c.decodeIfPresent(Bool.self, forKey: .steam) ?? false
        icon = try c.decodeIfPresent(String.self, forKey: .icon) ?? ""
        hasImage = try c.decodeIfPresent(Bool.self, forKey: .hasImage) ?? false
        ignored = try c.decodeIfPresent([String].self, forKey: .ignored) ?? []
    }

    /// "SHA1, 6 digits, 30 s" (Steam: "Steam Guard").
    var detail: String {
        steam ? "Steam Guard" : "\(algorithm), \(digits) digits, \(period) s"
    }
}

/// The key name suggested for a new OTP entry (the CLI's import rule: OTP_<ISSUER>_<ACCOUNT>).
enum OTPKeyName {
    static func suggest(issuer: String, account: String, prefix: String = "OTP_") -> String {
        func part(_ s: String) -> String {
            var out = ""
            var lastUnderscore = true
            for ch in s.uppercased() {
                if ch.isASCII, ch.isLetter || ch.isNumber {
                    out.append(ch)
                    lastUnderscore = false
                } else if !lastUnderscore {
                    out.append("_")
                    lastUnderscore = true
                }
            }
            while out.hasSuffix("_") { out.removeLast() }
            return out
        }
        var n = [part(issuer), part(account)].filter { !$0.isEmpty }.joined(separator: "_")
        if n.isEmpty { n = "ENTRY" }
        n = prefix + n
        if n.count > 100 { n = String(n.prefix(100)); while n.hasSuffix("_") { n.removeLast() } }
        return n
    }
}

/// PreviewOTPImport: what an import text would add.
struct OTPImportPreview: Decodable, Equatable, Sendable {
    struct Entry: Decodable, Equatable, Sendable, Identifiable {
        let key: String
        let name: String
        let error: String
        var id: String { key.isEmpty ? name : key }

        init(key: String = "", name: String, error: String = "") {
            self.key = key
            self.name = name
            self.error = error
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
            name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
            error = try c.decodeIfPresent(String.self, forKey: .error) ?? ""
        }

        enum CodingKeys: String, CodingKey { case key, name, error }
    }

    let entries: [Entry]
    let warnings: [String]

    init(entries: [Entry], warnings: [String] = []) {
        self.entries = entries
        self.warnings = warnings
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entries = try c.decodeIfPresent([Entry].self, forKey: .entries) ?? []
        warnings = try c.decodeIfPresent([String].self, forKey: .warnings) ?? []
    }

    enum CodingKeys: String, CodingKey { case entries, warnings }

    /// The entries that would be stored.
    var importable: [Entry] { entries.filter { $0.error.isEmpty } }
}

/// ImportOTP: what was stored, what existed already (never replaced) and what was refused.
struct OTPImportResult: Decodable, Equatable, Sendable {
    let added: [OTPImportPreview.Entry]
    let existing: [String]
    let refused: [OTPImportPreview.Entry]
    let warnings: [String]

    init(added: [OTPImportPreview.Entry], existing: [String] = [], refused: [OTPImportPreview.Entry] = [],
         warnings: [String] = []) {
        self.added = added
        self.existing = existing
        self.refused = refused
        self.warnings = warnings
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        added = try c.decodeIfPresent([OTPImportPreview.Entry].self, forKey: .added) ?? []
        existing = try c.decodeIfPresent([String].self, forKey: .existing) ?? []
        refused = try c.decodeIfPresent([OTPImportPreview.Entry].self, forKey: .refused) ?? []
        warnings = try c.decodeIfPresent([String].self, forKey: .warnings) ?? []
    }

    enum CodingKeys: String, CodingKey { case added, existing, refused, warnings }

    /// The one-line result shown after an import.
    var summary: String {
        var s = "Imported \(added.count) OTP \(added.count == 1 ? "entry" : "entries") locally."
        if !existing.isEmpty { s += " Already there, not replaced: \(existing.joined(separator: ", "))." }
        if !refused.isEmpty { s += " Refused: \(refused.map(\.name).joined(separator: ", "))." }
        return s
    }
}

/// PreviewOTPExport / ExportOTP (the latter with `uris`, which hold the seeds).
struct OTPExportInfo: Decodable, Equatable, Sendable {
    struct LeftOut: Decodable, Equatable, Sendable, Identifiable {
        let label: String
        let reason: String
        var id: String { label }

        init(label: String, reason: String) {
            self.label = label
            self.reason = reason
        }
    }

    let count: Int
    let environments: [String]
    let qrCodes: Int
    /// Entries the migration format cannot carry (Steam, period != 30, 7 digits), by name.
    let leftOut: [LeftOut]
    /// Environments that were not unlocked (or do not decrypt).
    let skippedEnvironments: [String]
    /// Environments' secrets that are not OTP entries.
    let notOTP: [String]
    let uris: [String]

    enum CodingKeys: String, CodingKey {
        case count, environments, uris
        case qrCodes = "qr_codes"
        case leftOut = "left_out"
        case skippedEnvironments = "skipped_environments"
        case notOTP = "not_otp"
    }

    init(count: Int, environments: [String], qrCodes: Int, leftOut: [LeftOut] = [], skippedEnvironments: [String] = [],
         notOTP: [String] = [], uris: [String] = []) {
        self.count = count
        self.environments = environments
        self.qrCodes = qrCodes
        self.leftOut = leftOut
        self.skippedEnvironments = skippedEnvironments
        self.notOTP = notOTP
        self.uris = uris
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        count = try c.decodeIfPresent(Int.self, forKey: .count) ?? 0
        environments = try c.decodeIfPresent([String].self, forKey: .environments) ?? []
        qrCodes = try c.decodeIfPresent(Int.self, forKey: .qrCodes) ?? 0
        leftOut = try c.decodeIfPresent([LeftOut].self, forKey: .leftOut) ?? []
        skippedEnvironments = try c.decodeIfPresent([String].self, forKey: .skippedEnvironments) ?? []
        notOTP = try c.decodeIfPresent([String].self, forKey: .notOTP) ?? []
        uris = try c.decodeIfPresent([String].self, forKey: .uris) ?? []
    }

    /// "QR code 2 of 5" for the page `index` (0-based).
    func pageTitle(_ index: Int) -> String { "QR code \(index + 1) of \(uris.count)" }
}

extension OTPExportInfo.LeftOut {
    enum CodingKeys: String, CodingKey { case label, reason }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
    }
}

/// ListIconPacks / ImportDeviceIconPack entry. `source`: "vault" (a secret of the environment) or "device".
struct IconPackInfo: Decodable, Equatable, Sendable, Identifiable {
    let source: String
    let key: String
    let uuid: String
    let name: String
    let version: Int
    let icons: Int
    let size: Int
    let error: String
    var id: String { source + "/" + (key.isEmpty ? uuid : key) }

    init(source: String, key: String = "", uuid: String = "", name: String = "", version: Int = 1, icons: Int = 0,
         size: Int = 0, error: String = "") {
        self.source = source
        self.key = key
        self.uuid = uuid
        self.name = name
        self.version = version
        self.icons = icons
        self.size = size
        self.error = error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        source = try c.decodeIfPresent(String.self, forKey: .source) ?? ""
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        uuid = try c.decodeIfPresent(String.self, forKey: .uuid) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 0
        icons = try c.decodeIfPresent(Int.self, forKey: .icons) ?? 0
        size = try c.decodeIfPresent(Int.self, forKey: .size) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error) ?? ""
    }

    enum CodingKeys: String, CodingKey { case source, key, uuid, name, version, icons, size, error }

    var isDevice: Bool { source == "device" }
    /// "Icon pack: name, N icons".
    var line: String { FileText.packLine(name: name, icons: icons) }
}

/// IconPackIcons entry; the icon= reference of a pick is "<uuid>/<filename>".
struct IconPackIcon: Decodable, Equatable, Sendable, Identifiable {
    let filename: String
    let name: String
    let issuers: [String]
    var id: String { filename }

    init(filename: String, name: String = "", issuers: [String] = []) {
        self.filename = filename
        self.name = name
        self.issuers = issuers
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        filename = try c.decode(String.self, forKey: .filename)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        issuers = try c.decodeIfPresent([String].self, forKey: .issuers) ?? []
    }

    enum CodingKeys: String, CodingKey { case filename, name, issuers }

    func ref(uuid: String) -> String { uuid + "/" + filename }
}

/// FileSecretInfo.
struct FileSecretInfo: Decodable, Equatable, Sendable {
    let name: String
    let size: Int

    init(name: String, size: Int) {
        self.name = name
        self.size = size
    }
}

/// ExportDotEnvWithNote: the text for the clipboard only; `note` says what was skipped.
struct DotEnvExport: Equatable, Sendable {
    let text: String
    let note: String
    let skipped: Int
}

/// ListRemoteBranches (nothing cloned).
struct RemoteBranches: Decodable, Equatable, Sendable {
    let `default`: String
    let branches: [String]
    /// The remote has no commits: AddRepo starts it.
    let empty: Bool

    init(default def: String, branches: [String], empty: Bool = false) {
        self.default = def
        self.branches = branches
        self.empty = empty
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.default = try c.decodeIfPresent(String.self, forKey: .default) ?? ""
        branches = try c.decodeIfPresent([String].self, forKey: .branches) ?? []
        empty = try c.decodeIfPresent(Bool.self, forKey: .empty) ?? false
    }

    enum CodingKeys: String, CodingKey { case `default`, branches, empty }

    /// A picker is worth showing.
    var offersChoice: Bool { !empty && branches.count > 1 }
}

/// ListBranches of an added repo.
struct RepoBranches: Decodable, Equatable, Sendable {
    let `default`: String
    let branches: [String]
    let empty: Bool
    let current: String
    let kind: String

    init(default def: String, branches: [String], empty: Bool = false, current: String, kind: String = "project") {
        self.default = def
        self.branches = branches
        self.empty = empty
        self.current = current
        self.kind = kind
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.default = try c.decodeIfPresent(String.self, forKey: .default) ?? ""
        branches = try c.decodeIfPresent([String].self, forKey: .branches) ?? []
        empty = try c.decodeIfPresent(Bool.self, forKey: .empty) ?? false
        current = try c.decodeIfPresent(String.self, forKey: .current) ?? ""
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
    }

    enum CodingKeys: String, CodingKey { case `default`, branches, empty, current, kind }
}

/// The branch picker shown before a repo is added (project vaults; an org vault is refused on any
/// branch but the default, and the picker says so).
struct PendingBranchChoice: Equatable {
    let url: String
    let branches: RemoteBranches
    var selected: String
}

/// The Show-as-QR seed URI of one OTP entry, held only while its screen is open.
struct OTPShare: Equatable {
    let ref: EnvRef
    let key: String
    let uri: String
}

/// The migration URIs of an export, held only while their screen is open.
struct OTPExportShown: Equatable {
    let repo: String
    let project: String
    let info: OTPExportInfo
}

/// Texts of the typed-secret screens (the same wording as Android).
enum TypedText {
    static let otpTapHint = "Tap a code to copy it."
    static func otpIsTyped(_ key: String) -> String {
        "\(key) is an OTP entry: use its row on the key list (code, Reveal seed, Show as QR)."
    }
    static func fileIsTyped(_ key: String) -> String {
        "\(key) is a file: Save to Files or Share it, it is not shown as text."
    }
    static func packIsTyped(_ key: String) -> String {
        "\(key) is an icon pack: manage it on the icon packs screen."
    }
    static func unknownIsTyped(_ key: String) -> String {
        "\(key) has a value type this version of pqvolt does not know: update pqvolt."
    }
    static let seedWarning = "Anyone who sees this seed can generate your codes. Hidden again in a few seconds."
    static let qrWarning = "This QR code holds the seed: anyone who photographs it (or this screen) can generate the "
        + "codes. Scan it only with your own device."
    static let capturedHidden = "Hidden while the screen is recorded or mirrored."
    static let emptyRepoStarted = "The repo had no commits: pqvolt started it (an empty commit, pushed to the default branch)."
    static let orgBranchNote = "Org vaults always use the default branch; a project vault uses the branch you pick."
    static let switchRefusedHint = "Push or discard the local changes of this repo first, then switch the branch."
}
