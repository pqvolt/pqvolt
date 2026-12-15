import Foundation

@testable import Nvolt

/// What the app last copied (SecretPasteboard.testCopies, set up by the test class): unit tests do
/// not read the simulator's system pasteboard, whose reads intermittently never return in the test
/// host (see SecretPasteboard.testCopies).
func copiedText() -> String? {
    SecretPasteboard.testCopies?.last
}
