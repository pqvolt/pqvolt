import XCTest

extension XCUIApplication {
    /// Scrolls a List up until `element` is on screen AND clear of the bottom of the window.
    ///
    /// On iOS 26 an iPhone shows `.searchable` as a floating search bar over the bottom of the list: a row
    /// there reports `isHittable` yet a tap lands on the search bar (the "Import .env" / "Copy as .env" rows
    /// of the key list sit there on a phone). So the row must also be above the bottom band; at the end of a
    /// list (the row cannot move further up) the last position is used.
    func scrollClear(_ element: XCUIElement, maxSwipes: Int = 8) {
        let window = windows.firstMatch
        var lastY = -1.0
        for _ in 0..<maxSwipes {
            if element.exists, element.isHittable {
                let f = element.frame
                if f.maxY < window.frame.height - 150, f.minY > 110 { return }
                if f.minY == lastY { return } // the list does not move any more
                lastY = f.minY
            }
            swipeUp()
        }
    }

    /// Scrolls a List down until `element` is clear of the top bar (a row scrolled up under the translucent
    /// navigation bar still reports `isHittable`, but a tap lands on the bar).
    func scrollClearOfTop(_ element: XCUIElement, maxSwipes: Int = 6) {
        for _ in 0..<maxSwipes {
            if element.exists, element.isHittable, element.frame.minY > 120 { return }
            swipeDown()
        }
    }
}
