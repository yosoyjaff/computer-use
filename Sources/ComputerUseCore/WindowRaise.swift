import AppKit
import ApplicationServices
import CoreGraphics
import Foundation

// Private but long-standing AX SPI that maps an AX window element to its CGWindowID.
@_silgen_name("_AXUIElementGetWindow")
private func _AXUIElementGetWindow(_ element: AXUIElement, _ windowID: UnsafeMutablePointer<CGWindowID>) -> AXError

/// Codex-style background window handling.
///
/// Apps such as Chrome stop painting a window while another of their own windows covers it
/// (`document.visibilityState == "hidden"`), so a capture returns a stale frame. Raising the
/// window through Accessibility (`AXRaise`) reorders it *inside its app* without activating
/// the app, so the user's frontmost app and keyboard focus are left alone.
public enum WindowRaise {
    /// Time Chromium/WebKit need to repaint a window that was just uncovered.
    public static let defaultSettle: TimeInterval = 1.0

    /// The CGWindowID behind an AX window element, if the SPI is available.
    public static func windowID(of element: AXUIElement) -> CGWindowID? {
        var id: CGWindowID = 0
        guard _AXUIElementGetWindow(element, &id) == .success, id != 0 else { return nil }
        return id
    }

    /// The AX window element of `pid` whose CGWindowID is `windowID`, plus its index in `kAXWindowsAttribute`.
    public static func axWindow(pid: pid_t, windowID: CGWindowID) -> (index: Int, element: AXUIElement)? {
        let app = AXUIElementCreateApplication(pid)
        var value: CFTypeRef?
        guard AXUIElementCopyAttributeValue(app, kAXWindowsAttribute as CFString, &value) == .success,
              let windows = value as? [AXUIElement] else { return nil }
        for (index, window) in windows.enumerated() where Self.windowID(of: window) == windowID {
            return (index, window)
        }
        return nil
    }

    /// True when another on-screen window of the same process sits above `windowID` and overlaps it.
    public static func isCoveredBySameApp(pid: pid_t, windowID: CGWindowID) -> Bool {
        guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
                as? [[String: Any]] else { return false }
        var above: [CGRect] = []
        for info in list { // front-to-back order
            let id = (info[kCGWindowNumber as String] as? NSNumber)?.uint32Value ?? 0
            let owner = (info[kCGWindowOwnerPID as String] as? NSNumber)?.int32Value ?? 0
            let layer = (info[kCGWindowLayer as String] as? NSNumber)?.intValue ?? 0
            var rect = CGRect.zero
            if let bounds = info[kCGWindowBounds as String] as? NSDictionary {
                CGRectMakeWithDictionaryRepresentation(bounds, &rect)
            }
            if id == windowID {
                return above.contains { $0.intersects(rect) }
            }
            if owner == pid, layer == 0, rect.width > 40, rect.height > 40 {
                above.append(rect)
            }
        }
        return false
    }

    /// Raise `windowID` inside its app without activating the app. Returns true if a raise happened.
    @discardableResult
    public static func raiseIfCovered(
        pid: pid_t,
        windowID: CGWindowID,
        settle: TimeInterval = defaultSettle,
        force: Bool = false
    ) -> Bool {
        guard force || isCoveredBySameApp(pid: pid, windowID: windowID),
              let target = axWindow(pid: pid, windowID: windowID) else { return false }
        guard AXUIElementPerformAction(target.element, kAXRaiseAction as CFString) == .success else { return false }
        if settle > 0 { Thread.sleep(forTimeInterval: settle) }
        return true
    }

    /// Makes `windowID` the app's front and main window (AXRaise + AXMain), without
    /// activating the app, so keys posted to the app land in it. Returns true when it
    /// had to change anything; settles only in that case.
    @discardableResult
    public static func makeMainWindow(pid: pid_t, windowID: CGWindowID, settle: TimeInterval = 0.6) -> Bool {
        guard let target = axWindow(pid: pid, windowID: windowID) else { return false }
        let covered = isCoveredBySameApp(pid: pid, windowID: windowID)
        var isMain: AnyObject?
        let alreadyMain = AXUIElementCopyAttributeValue(target.element, kAXMainAttribute as CFString, &isMain) == .success
            && (isMain as? Bool) == true
        guard covered || !alreadyMain else { return false }
        AXUIElementPerformAction(target.element, kAXRaiseAction as CFString)
        AXUIElementSetAttributeValue(target.element, kAXMainAttribute as CFString, kCFBooleanTrue)
        if settle > 0 { Thread.sleep(forTimeInterval: settle) }
        return true
    }
}
