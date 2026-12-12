import SwiftUI

/// AP7 (as Android's D1): the dev family (bundle ID dev.vanlid.pqvolt.dev, project.yml
/// configuration Dev, PQVOLT_UPDATE_FAMILY=dev) shows a DEV marker on every screen and a
/// "-dev" version string, so it is never taken for the release app.
enum DevFamily {
    /// True in the dev family (Info.plist PQVOLTUpdateFamily == dev).
    static func isDev(_ bundle: Bundle = .main) -> Bool { AppUpdateIdentity.fromBundle(bundle).isDev }

    /// "1.0.25.3 (1002504)" in the release app, "1.0.25.3-dev (1002504)" in the dev family
    /// (the Android dev build's versionNameSuffix).
    static func versionText(_ bundle: Bundle = .main) -> String {
        let info = bundle.infoDictionary ?? [:]
        let short = info["CFBundleShortVersionString"] as? String ?? "?"
        let build = info["CFBundleVersion"] as? String ?? "?"
        return "\(short)\(isDev(bundle) ? "-dev" : "") (\(build))"
    }

    /// The Settings > About line of the dev family (Android DEV_ABOUT_TEXT).
    static let aboutText = "Development build (dev.vanlid.pqvolt.dev): a separate app next to pqvolt, built from "
        + "develop. Its keys and data are its own."
}

/// The orange "DEV" tag.
struct DevMarker: View {
    var body: some View {
        Text("DEV")
            .font(.caption.bold())
            .foregroundStyle(Color(red: 0x16 / 255, green: 0x23 / 255, blue: 0x3F / 255))
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(Color(red: 1, green: 0xB0 / 255, blue: 0x20 / 255), in: RoundedCornerShape())
            .accessibilityLabel("Development build")
            .accessibilityIdentifier("devMarker")
    }
}

private struct RoundedCornerShape: Shape {
    func path(in rect: CGRect) -> Path { RoundedRectangle(cornerRadius: 4).path(in: rect) }
}

extension View {
    /// A thin strip with the DEV marker above the screen, in the dev family only.
    @ViewBuilder func devFamilyMarker(_ dev: Bool = DevFamily.isDev()) -> some View {
        if dev {
            safeAreaInset(edge: .top, spacing: 0) {
                HStack { DevMarker(); Spacer() }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 2)
            }
        } else {
            self
        }
    }
}
