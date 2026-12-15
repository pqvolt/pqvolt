import Combine

/// The hook ViewInspector needs to inspect a view's own `@State` while it is hosted (NvoltTests
/// screen tests, e.g. the Join name field): the view holds one and forwards `notice` to `visit`.
/// Nothing else uses it; it is no test code and no test package (those stay in NvoltTests).
final class Inspection<V>: @unchecked Sendable {
    let notice = PassthroughSubject<UInt, Never>()
    var callbacks = [UInt: (V) -> Void]()

    func visit(_ view: V, _ line: UInt) {
        if let callback = callbacks.removeValue(forKey: line) {
            callback(view)
        }
    }
}
