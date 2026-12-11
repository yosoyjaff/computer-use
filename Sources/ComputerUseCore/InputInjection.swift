import AppKit
import ApplicationServices
import CoreGraphics
import Foundation

public struct ScreenPoint: Codable {
    public let x: Double
    public let y: Double

    public init(x: Double, y: Double) {
        self.x = x
        self.y = y
    }

    public var cgPoint: CGPoint {
        CGPoint(x: x, y: y)
    }
}

public struct CursorPosition: Codable {
    public let x: Double
    public let y: Double

    public init(x: Double, y: Double) {
        self.x = x
        self.y = y
    }

    public init(_ point: CGPoint) {
        self.init(x: point.x, y: point.y)
    }
}

public enum MouseButton: String, Codable {
    case left
    case right
    case middle

    fileprivate var cgButton: CGMouseButton {
        switch self {
        case .left:
            return .left
        case .right:
            return .right
        case .middle:
            return .center
        }
    }

    fileprivate var downEventType: CGEventType {
        switch self {
        case .left:
            return .leftMouseDown
        case .right:
            return .rightMouseDown
        case .middle:
            return .otherMouseDown
        }
    }

    fileprivate var upEventType: CGEventType {
        switch self {
        case .left:
            return .leftMouseUp
        case .right:
            return .rightMouseUp
        case .middle:
            return .otherMouseUp
        }
    }
}

public struct ClickResult: Codable {
    public let pid: Int32
    public let appName: String?
    public let point: ScreenPoint
    public let mouseButton: MouseButton
    public let clickCount: Int
    public let cursorBefore: CursorPosition
    public let cursorAfter: CursorPosition
    public let cursorMoved: Bool
    /// Set when the click went into a background Chromium tab through AppleScript
    /// (see ChromiumScriptClick): the page element that received it.
    public var scriptedElement: String? = nil

    public init(
        pid: Int32,
        appName: String?,
        point: ScreenPoint,
        mouseButton: MouseButton,
        clickCount: Int,
        cursorBefore: CursorPosition,
        cursorAfter: CursorPosition,
        cursorMoved: Bool
    ) {
        self.pid = pid
        self.appName = appName
        self.point = point
        self.mouseButton = mouseButton
        self.clickCount = clickCount
        self.cursorBefore = cursorBefore
        self.cursorAfter = cursorAfter
        self.cursorMoved = cursorMoved
    }
}

public struct TextInjectionResult: Codable {
    public let pid: Int32
    public let appName: String?
    public let text: String
    public let charactersSent: Int
    public let strategy: TextInjectionStrategy
    public let deliveryMode: InteractionDeliveryMode
    public let clipboardRestored: Bool
    public let restoredFocus: Bool
    public let frontmostBefore: FrontmostAppState
    public let frontmostAfter: FrontmostAppState

    public init(
        pid: Int32,
        appName: String?,
        text: String,
        charactersSent: Int,
        strategy: TextInjectionStrategy,
        deliveryMode: InteractionDeliveryMode,
        clipboardRestored: Bool,
        restoredFocus: Bool,
        frontmostBefore: FrontmostAppState,
        frontmostAfter: FrontmostAppState
    ) {
        self.pid = pid
        self.appName = appName
        self.text = text
        self.charactersSent = charactersSent
        self.strategy = strategy
        self.deliveryMode = deliveryMode
        self.clipboardRestored = clipboardRestored
        self.restoredFocus = restoredFocus
        self.frontmostBefore = frontmostBefore
        self.frontmostAfter = frontmostAfter
    }
}

public enum TextInjectionStrategy: String, Codable {
    case auto
    case unicodeEvent
    case pasteboard
    /// Inserts text through the focused element's AXSelectedText attribute.
    /// Fully background: no key events, no clipboard, no focus change.
    case accessibility
}

public enum ScrollDirection: String, Codable {
    case up
    case down
    case left
    case right
}

public enum ScrollStrategy: String, Codable {
    case accessibilityAction
    case eventInjection
}

public struct DragResult: Codable {
    public let pid: Int32
    public let appName: String?
    public let from: ScreenPoint
    public let to: ScreenPoint

    public init(pid: Int32, appName: String?, from: ScreenPoint, to: ScreenPoint) {
        self.pid = pid
        self.appName = appName
        self.from = from
        self.to = to
    }
}

public struct ScrollResult: Codable {
    public let pid: Int32
    public let appName: String?
    public let direction: ScrollDirection
    public let amount: Int
    public let deltaX: Int32
    public let deltaY: Int32
    public let strategy: ScrollStrategy
    public let targetPoint: ScreenPoint?

    public init(
        pid: Int32,
        appName: String?,
        direction: ScrollDirection,
        amount: Int,
        deltaX: Int32,
        deltaY: Int32,
        strategy: ScrollStrategy,
        targetPoint: ScreenPoint?
    ) {
        self.pid = pid
        self.appName = appName
        self.direction = direction
        self.amount = amount
        self.deltaX = deltaX
        self.deltaY = deltaY
        self.strategy = strategy
        self.targetPoint = targetPoint
    }
}

public enum ComputerUseCoreError: LocalizedError {
    case missingAccessibilityPermission
    case missingScreenRecordingPermission
    case processNotFound(pid_t)
    case windowNotFound(pid: pid_t, windowID: UInt32?)
    case uiElementNotFound(pid: pid_t, windowIndex: Int, path: [Int])
    case eventSourceUnavailable
    case eventCreationFailed(String)
    case pngEncodingFailed
    case fileWriteFailed(String)
    case unsupportedFeature(String)
    case invalidArgument(String)
    case captureFailed(String)
    case uiActionUnsupported(String)
    case accessibilityOperationFailed(String)
    case appNotAllowed(String)
    case desktopSessionConflict(String)
    case staleSnapshot(appName: String)

    public var errorDescription: String? {
        switch self {
        case .missingAccessibilityPermission:
            return "Accessibility permission is required before Computer Use can inject input."
        case .missingScreenRecordingPermission:
            return "Screen Recording permission is required before Computer Use can capture window images."
        case .processNotFound(let pid):
            return "Could not find a running app for PID=\(pid)."
        case .windowNotFound(let pid, let windowID):
            if let windowID {
                return "Could not find windowID=\(windowID) for PID=\(pid)."
            }

            return "Could not find a captureable window for PID=\(pid)."
        case .uiElementNotFound(let pid, let windowIndex, let path):
            let renderedPath = path.isEmpty ? "(root)" : path.map(String.init).joined(separator: ",")
            return "Could not resolve a UI element for PID=\(pid) at windowIndex=\(windowIndex), path=\(renderedPath)."
        case .eventSourceUnavailable:
            return "Failed to create a private CGEventSource."
        case .eventCreationFailed(let kind):
            return "Failed to create \(kind) CGEvent."
        case .pngEncodingFailed:
            return "Failed to encode the captured image as PNG."
        case .fileWriteFailed(let path):
            return "Failed to write the captured image to \(path)."
        case .unsupportedFeature(let feature):
            return "\(feature) is not available on this macOS version."
        case .invalidArgument(let message):
            return message
        case .captureFailed(let message):
            return message
        case .uiActionUnsupported(let message):
            return message
        case .accessibilityOperationFailed(let message):
            return message
        case .appNotAllowed(let message):
            return message
        case .desktopSessionConflict(let message):
            return message
        case .staleSnapshot(let appName):
            return "The user changed '\(appName)'. Re-query the latest state with `get_app_state` before sending more actions."
        }
    }
}

public enum InputInjector {
    public static func click(
        pid: pid_t,
        at point: ScreenPoint,
        button: MouseButton = .left,
        clickCount: Int = 1,
        downUpDelay: TimeInterval = 0.05,
        settleDelay: TimeInterval = 0.2,
        preserveFocus: Bool = true
    ) throws -> ClickResult {
        guard AXIsProcessTrusted() else {
            throw ComputerUseCoreError.missingAccessibilityPermission
        }
        try Allowlist.require(pid: pid)
        guard clickCount > 0 else {
            throw ComputerUseCoreError.invalidArgument("click_count must be greater than 0.")
        }

        let app = try requireRunningApp(pid: pid)
        let cursorBefore = CursorPosition(NSEvent.mouseLocation)
        let source = try makeEventSource()
        let targetWindow = windowID(for: pid, at: point.cgPoint)
        // A background Chromium browser drops synthetic mouse events; click the page
        // through the browser's AppleScript instead, which never activates it.
        if ProcessInfo.processInfo.environment["CU_DEBUG_SCRIPT_CLICK"] != nil {
            FileHandle.standardError.write("click: front=\(NSWorkspace.shared.frontmostApplication?.processIdentifier ?? -1) chromium=\(isChromiumBrowser(app)) window=\(String(describing: windowID(for: pid, at: point.cgPoint, exact: true)))\n".data(using: .utf8)!)
        }
        if NSWorkspace.shared.frontmostApplication?.processIdentifier != pid,
           isChromiumBrowser(app),
           let windowID = windowID(for: pid, at: point.cgPoint, exact: true),
           let scripted = ChromiumScriptClick.click(
               app: app, windowID: windowID, at: point.cgPoint, button: button, clickCount: clickCount
           ) {
            Thread.sleep(forTimeInterval: settleDelay)
            var result = ClickResult(
                pid: pid,
                appName: app.localizedName,
                point: point,
                mouseButton: button,
                clickCount: clickCount,
                cursorBefore: cursorBefore,
                cursorAfter: cursorBefore,
                cursorMoved: false
            )
            result.scriptedElement = scripted.element
            return result
        }

        let focusGuard = preserveFocus ? FocusGuard(targetPID: pid) : nil

        for index in 0..<clickCount {
            guard
                let mouseDown = CGEvent(
                    mouseEventSource: source,
                    mouseType: button.downEventType,
                    mouseCursorPosition: point.cgPoint,
                    mouseButton: button.cgButton
                ),
                let mouseUp = CGEvent(
                    mouseEventSource: source,
                    mouseType: button.upEventType,
                    mouseCursorPosition: point.cgPoint,
                    mouseButton: button.cgButton
                )
            else {
                throw ComputerUseCoreError.eventCreationFailed("mouse click")
            }

            let clickState = Int64(index + 1)
            mouseDown.setIntegerValueField(.mouseEventClickState, value: clickState)
            mouseUp.setIntegerValueField(.mouseEventClickState, value: clickState)
            tag(mouseDown, windowID: targetWindow)
            tag(mouseUp, windowID: targetWindow)

            mouseDown.postToPid(pid)
            Thread.sleep(forTimeInterval: downUpDelay)
            mouseUp.postToPid(pid)

            if index + 1 < clickCount {
                Thread.sleep(forTimeInterval: downUpDelay)
            }
        }
        Thread.sleep(forTimeInterval: settleDelay)
        focusGuard?.restoreIfStolen()

        let cursorAfter = CursorPosition(NSEvent.mouseLocation)
        let cursorMoved = abs(cursorAfter.x - cursorBefore.x) > 1 || abs(cursorAfter.y - cursorBefore.y) > 1

        return ClickResult(
            pid: pid,
            appName: app.localizedName,
            point: point,
            mouseButton: button,
            clickCount: clickCount,
            cursorBefore: cursorBefore,
            cursorAfter: cursorAfter,
            cursorMoved: cursorMoved
        )
    }

    public static func typeText(
        pid: pid_t,
        text: String,
        strategy: TextInjectionStrategy = .auto,
        deliveryMode: InteractionDeliveryMode = .background,
        restoreFocus: Bool = false,
        keystrokeDelay: TimeInterval = 0.01
    ) throws -> TextInjectionResult {
        guard AXIsProcessTrusted() else {
            throw ComputerUseCoreError.missingAccessibilityPermission
        }
        try Allowlist.require(pid: pid)

        let app = try requireRunningApp(pid: pid)
        var resolvedStrategy = resolvedTextInjectionStrategy(
            requested: strategy,
            app: app,
            text: text
        )

        if strategy == .auto, deliveryMode == .background, !isLikelyCustomRendered(app) {
            // Cheapest, least intrusive path first: no events, no clipboard.
            if insertTextViaAccessibility(pid: pid, text: text) {
                resolvedStrategy = .accessibility
            }
        }

        let outcome: (frontmostBefore: FrontmostAppState, frontmostAfter: FrontmostAppState, clipboardRestored: Bool)
        switch resolvedStrategy {
        case .accessibility:
            let frontmost = InteractionDelivery.frontmostAppState()
            if strategy == .accessibility, !insertTextViaAccessibility(pid: pid, text: text) {
                throw ComputerUseCoreError.accessibilityOperationFailed(
                    "The focused element of \(app.localizedName ?? "PID=\(pid)") does not accept text through Accessibility. Retry with strategy=auto or unicodeEvent."
                )
            }
            outcome = (frontmostBefore: frontmost, frontmostAfter: frontmost, clipboardRestored: false)
        case .pasteboard:
            let paste = try PasteboardInjector.pasteText(
                text,
                into: pid,
                mode: deliveryMode,
                restoreFocus: restoreFocus
            )
            outcome = (
                frontmostBefore: paste.frontmostBefore,
                frontmostAfter: paste.frontmostAfter,
                clipboardRestored: paste.clipboardRestored
            )
        case .unicodeEvent:
            let source = try makeEventSource()
            let delivery = try InteractionDelivery.perform(
                targetPID: pid,
                mode: deliveryMode,
                restoreFocus: restoreFocus
            ) {
                for scalar in text.unicodeScalars {
                    let fragment = String(scalar)
                    let utf16 = Array(fragment.utf16)

                    guard
                        let keyDown = CGEvent(keyboardEventSource: source, virtualKey: 0, keyDown: true),
                        let keyUp = CGEvent(keyboardEventSource: source, virtualKey: 0, keyDown: false)
                    else {
                        throw ComputerUseCoreError.eventCreationFailed("keyboard event")
                    }

                    keyDown.keyboardSetUnicodeString(stringLength: utf16.count, unicodeString: utf16)
                    keyUp.keyboardSetUnicodeString(stringLength: utf16.count, unicodeString: utf16)
                    keyDown.postToPid(pid)
                    keyUp.postToPid(pid)
                    Thread.sleep(forTimeInterval: keystrokeDelay)
                }
            }
            outcome = (
                frontmostBefore: delivery.frontmostBefore,
                frontmostAfter: delivery.frontmostAfter,
                clipboardRestored: false
            )
        case .auto:
            fatalError("auto strategy must be resolved before dispatch")
        }

        return TextInjectionResult(
            pid: pid,
            appName: app.localizedName,
            text: text,
            charactersSent: text.count,
            strategy: resolvedStrategy,
            deliveryMode: deliveryMode,
            clipboardRestored: outcome.clipboardRestored,
            restoredFocus: restoreFocus,
            frontmostBefore: outcome.frontmostBefore,
            frontmostAfter: outcome.frontmostAfter
        )
    }

    public static func drag(
        pid: pid_t,
        from: ScreenPoint,
        to: ScreenPoint,
        steps: Int = 10,
        stepDelay: TimeInterval = 0.01,
        settleDelay: TimeInterval = 0.3,
        preserveFocus: Bool = true
    ) throws -> DragResult {
        guard AXIsProcessTrusted() else {
            throw ComputerUseCoreError.missingAccessibilityPermission
        }
        try Allowlist.require(pid: pid)

        let app = try requireRunningApp(pid: pid)
        let source = try makeEventSource()
        let targetWindow = windowID(for: pid, at: from.cgPoint)
        let focusGuard = preserveFocus ? FocusGuard(targetPID: pid) : nil

        // Mouse down at start
        guard let mouseDown = CGEvent(
            mouseEventSource: source,
            mouseType: .leftMouseDown,
            mouseCursorPosition: from.cgPoint,
            mouseButton: .left
        ) else {
            throw ComputerUseCoreError.eventCreationFailed("drag mouse down")
        }
        tag(mouseDown, windowID: targetWindow)
        mouseDown.postToPid(pid)
        Thread.sleep(forTimeInterval: stepDelay)

        // Move in steps
        for i in 1...steps {
            let t = Double(i) / Double(steps)
            let x = from.x + (to.x - from.x) * t
            let y = from.y + (to.y - from.y) * t
            guard let mouseDrag = CGEvent(
                mouseEventSource: source,
                mouseType: .leftMouseDragged,
                mouseCursorPosition: CGPoint(x: x, y: y),
                mouseButton: .left
            ) else {
                throw ComputerUseCoreError.eventCreationFailed("drag mouse move")
            }
            tag(mouseDrag, windowID: targetWindow)
            mouseDrag.postToPid(pid)
            Thread.sleep(forTimeInterval: stepDelay)
        }

        // Mouse up at end
        guard let mouseUp = CGEvent(
            mouseEventSource: source,
            mouseType: .leftMouseUp,
            mouseCursorPosition: to.cgPoint,
            mouseButton: .left
        ) else {
            throw ComputerUseCoreError.eventCreationFailed("drag mouse up")
        }
        tag(mouseUp, windowID: targetWindow)
        mouseUp.postToPid(pid)
        Thread.sleep(forTimeInterval: settleDelay)
        focusGuard?.restoreIfStolen()

        return DragResult(pid: pid, appName: app.localizedName, from: from, to: to)
    }

    public static func scroll(
        pid: pid_t,
        direction: ScrollDirection,
        amount: Int = 3,
        at point: ScreenPoint? = nil,
        stepDelay: TimeInterval = 0.005,
        settleDelay: TimeInterval = 0.3
    ) throws -> ScrollResult {
        guard AXIsProcessTrusted() else {
            throw ComputerUseCoreError.missingAccessibilityPermission
        }
        try Allowlist.require(pid: pid)

        guard amount > 0 else {
            throw ComputerUseCoreError.invalidArgument("scroll amount must be greater than 0.")
        }

        let app = try requireRunningApp(pid: pid)
        let source = try makeEventSource()
        let unitDelta = scrollDelta(for: direction)
        let targetPoint = point?.cgPoint ?? preferredScrollLocation(pid: pid)
        let renderedTargetPoint = targetPoint.map(CursorPosition.init).map { ScreenPoint(x: $0.x, y: $0.y) }
        let actionCount = max(1, Int(ceil(Double(amount) / 12.0)))

        if point == nil, performAXScrollIfPossible(pid: pid, direction: direction, count: actionCount) {
            return ScrollResult(
                pid: pid,
                appName: app.localizedName,
                direction: direction,
                amount: amount,
                deltaX: Int32(amount) * unitDelta.deltaX,
                deltaY: Int32(amount) * unitDelta.deltaY,
                strategy: .accessibilityAction,
                targetPoint: renderedTargetPoint
            )
        }

        // Chromium drops wheel events posted to it while it is not the active app, but it
        // does take keys: scroll a background browser with arrow / page keys instead.
        if NSWorkspace.shared.frontmostApplication?.processIdentifier != pid,
           isChromiumBrowser(app),
           direction == .up || direction == .down {
            let pages = amount / 10
            let lines = amount % 10
            let pageKey: CGKeyCode = direction == .down ? 0x79 : 0x74   // Page Down / Page Up
            let lineKey: CGKeyCode = direction == .down ? 0x7D : 0x7E   // Down / Up arrow
            for (key, count) in [(pageKey, pages), (lineKey, lines * 3)] where count > 0 {
                for _ in 0..<count {
                    for isDown in [true, false] {
                        guard let keyEvent = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: isDown) else {
                            throw ComputerUseCoreError.eventCreationFailed("scroll key event")
                        }
                        keyEvent.postToPid(pid)
                        Thread.sleep(forTimeInterval: 0.012)
                    }
                }
            }
            Thread.sleep(forTimeInterval: settleDelay)
            return ScrollResult(
                pid: pid,
                appName: app.localizedName,
                direction: direction,
                amount: amount,
                deltaX: Int32(amount) * unitDelta.deltaX,
                deltaY: Int32(amount) * unitDelta.deltaY,
                strategy: .eventInjection,
                targetPoint: renderedTargetPoint
            )
        }

        for _ in 0..<amount {
            guard let scrollEvent = CGEvent(
                scrollWheelEvent2Source: source,
                units: .line,
                wheelCount: 2,
                wheel1: unitDelta.deltaY,
                wheel2: unitDelta.deltaX,
                wheel3: 0
            ) else {
                throw ComputerUseCoreError.eventCreationFailed("scroll event")
            }

            if let targetPoint {
                scrollEvent.location = targetPoint
                tag(scrollEvent, windowID: windowID(for: pid, at: targetPoint))
            }
            scrollEvent.postToPid(pid)
            Thread.sleep(forTimeInterval: stepDelay)
        }

        Thread.sleep(forTimeInterval: settleDelay)

        return ScrollResult(
            pid: pid,
            appName: app.localizedName,
            direction: direction,
            amount: amount,
            deltaX: Int32(amount) * unitDelta.deltaX,
            deltaY: Int32(amount) * unitDelta.deltaY,
            strategy: .eventInjection,
            targetPoint: renderedTargetPoint
        )
    }

    static func isChromiumBrowser(_ app: NSRunningApplication) -> Bool {
        let chromium: Set<String> = [
            "com.google.Chrome", "com.google.Chrome.beta", "com.google.Chrome.dev", "com.google.Chrome.canary",
            "org.chromium.Chromium", "com.brave.Browser", "com.microsoft.edgemac", "com.vivaldi.Vivaldi",
            "com.operasoftware.Opera", "company.thebrowser.Browser"
        ]
        return app.bundleIdentifier.map(chromium.contains) ?? false
    }

    private static func makeEventSource() throws -> CGEventSource {
        guard let source = CGEventSource(stateID: .privateState) else {
            throw ComputerUseCoreError.eventSourceUnavailable
        }
        return source
    }

    private static func scrollDelta(for direction: ScrollDirection) -> (deltaX: Int32, deltaY: Int32) {
        switch direction {
        case .up:
            return (deltaX: 0, deltaY: 1)
        case .down:
            return (deltaX: 0, deltaY: -1)
        case .left:
            return (deltaX: -1, deltaY: 0)
        case .right:
            return (deltaX: 1, deltaY: 0)
        }
    }

    private static func resolvedTextInjectionStrategy(
        requested: TextInjectionStrategy,
        app: NSRunningApplication,
        text: String
    ) -> TextInjectionStrategy {
        guard requested == .auto else {
            return requested
        }

        // Accented Latin text (á, ñ, ü...) types fine as unicode key events; only
        // IME scripts need the clipboard, which would clobber the user's copy buffer.
        if isLikelyCustomRendered(app) || text.unicodeScalars.contains(where: isIMEScript) {
            return .pasteboard
        }

        return .unicodeEvent
    }

    private static func isIMEScript(_ scalar: Unicode.Scalar) -> Bool {
        switch scalar.value {
        case 0x1100...0x11FF, 0x2E80...0x9FFF, 0xA960...0xA97F, 0xAC00...0xD7FF,
             0xF900...0xFAFF, 0xFF00...0xFFEF, 0x20000...0x2FA1F:
            return true
        default:
            return false
        }
    }

    private static func isLikelyCustomRendered(_ app: NSRunningApplication) -> Bool {
        let markers = [
            app.localizedName ?? "",
            app.bundleIdentifier ?? ""
        ]
        .joined(separator: " ")
        .lowercased()

        return [
            "slack",
            "discord",
            "notion",
            "wechat",
            "wework",
            "feishu",
            "lark",
            "codebuddy",
            "electron"
        ]
        .contains { markers.contains($0) }
    }

    /// Inserts `text` at the caret of the app's focused text element without
    /// touching the keyboard, the clipboard or app focus. Returns false (without
    /// side effects) whenever the result cannot be verified, so callers can fall back.
    private static func insertTextViaAccessibility(pid: pid_t, text: String) -> Bool {
        guard !text.isEmpty else { return false }
        let appElement = AXUIElementCreateApplication(pid)
        guard let focused = axElementAttribute(kAXFocusedUIElementAttribute as CFString, of: appElement) else {
            return false
        }
        let role = rawAXAttribute(kAXRoleAttribute as CFString, of: focused) as? String
        let subrole = rawAXAttribute(kAXSubroleAttribute as CFString, of: focused) as? String
        guard
            let role,
            ["AXTextField", "AXTextArea", "AXComboBox", "AXSearchField"].contains(role),
            subrole != "AXSecureTextField"
        else {
            return false
        }

        var settable = DarwinBoolean(false)
        guard
            AXUIElementIsAttributeSettable(focused, kAXSelectedTextAttribute as CFString, &settable) == .success,
            settable.boolValue,
            let before = rawAXAttribute(kAXValueAttribute as CFString, of: focused) as? String
        else {
            return false
        }

        guard AXUIElementSetAttributeValue(focused, kAXSelectedTextAttribute as CFString, text as CFTypeRef) == .success else {
            return false
        }
        let after = rawAXAttribute(kAXValueAttribute as CFString, of: focused) as? String
        return after != before && (after?.contains(text) ?? false)
    }

    /// Topmost on-screen window of `pid` containing `point` (CG global coordinates).
    static func windowID(for pid: pid_t, at point: CGPoint, exact: Bool = false) -> CGWindowID? {
        guard let infos = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
            return nil
        }
        var fallback: CGWindowID?
        for info in infos {
            guard
                (info[kCGWindowOwnerPID as String] as? Int32) == pid,
                (info[kCGWindowLayer as String] as? Int) == 0,
                let number = info[kCGWindowNumber as String] as? Int,
                let boundsDict = info[kCGWindowBounds as String] as? NSDictionary,
                let bounds = CGRect(dictionaryRepresentation: boundsDict)
            else {
                continue
            }
            if bounds.contains(point) {
                return CGWindowID(number)
            }
            if fallback == nil { fallback = CGWindowID(number) }
        }
        return exact ? nil : fallback
    }

    /// Routes a synthetic mouse event to a specific window so it lands even when
    /// that window is behind the user's frontmost app, instead of relying on
    /// whatever window is under the real pointer.
    private static func tag(_ event: CGEvent, windowID: CGWindowID?) {
        guard let windowID else { return }
        event.setIntegerValueField(.mouseEventWindowUnderMousePointer, value: Int64(windowID))
        event.setIntegerValueField(.mouseEventWindowUnderMousePointerThatCanHandleThisEvent, value: Int64(windowID))
    }

    /// Many apps call `activate` on mouse-down, which yanks the user out of the
    /// app they are working in. Remember who was frontmost and hand focus back.
    private struct FocusGuard {
        let targetPID: pid_t
        let previous: NSRunningApplication?

        init(targetPID: pid_t) {
            self.targetPID = targetPID
            let front = NSWorkspace.shared.frontmostApplication
            self.previous = front?.processIdentifier == targetPID ? nil : front
        }

        func restoreIfStolen() {
            guard
                let previous,
                !previous.isTerminated,
                NSWorkspace.shared.frontmostApplication?.processIdentifier == targetPID
            else {
                return
            }
            _ = previous.activate(options: [.activateIgnoringOtherApps])
        }
    }

    private static func preferredScrollLocation(pid: pid_t) -> CGPoint? {
        let appElement = AXUIElementCreateApplication(pid)
        let window = axElementAttribute(kAXFocusedWindowAttribute as CFString, of: appElement)
            ?? axArrayAttribute(kAXWindowsAttribute as CFString, of: appElement).first

        guard
            let window,
            let position = cgPointAttribute(kAXPositionAttribute as CFString, of: window),
            let size = cgSizeAttribute(kAXSizeAttribute as CFString, of: window)
        else {
            return nil
        }

        return CGPoint(
            x: position.x + size.width / 2,
            y: position.y + size.height / 2
        )
    }

    private static func performAXScrollIfPossible(
        pid: pid_t,
        direction: ScrollDirection,
        count: Int
    ) -> Bool {
        let appElement = AXUIElementCreateApplication(pid)
        let startElement = axElementAttribute(kAXFocusedUIElementAttribute as CFString, of: appElement)
            ?? axElementAttribute(kAXFocusedWindowAttribute as CFString, of: appElement)
            ?? axArrayAttribute(kAXWindowsAttribute as CFString, of: appElement).first
        var current = startElement

        while let element = current {
            let actions = axActionNames(of: element)
            if let action = scrollActionName(for: direction, availableActions: actions) {
                for _ in 0..<count {
                    let error = AXUIElementPerformAction(element, action as CFString)
                    guard error == .success else {
                        return false
                    }
                }
                return true
            }

            current = axElementAttribute(kAXParentAttribute as CFString, of: element)
        }

        if let startElement, let scrollable = findScrollableDescendant(from: startElement, direction: direction) {
            let actions = axActionNames(of: scrollable)
            guard let action = scrollActionName(for: direction, availableActions: actions) else {
                return false
            }

            for _ in 0..<count {
                let error = AXUIElementPerformAction(scrollable, action as CFString)
                guard error == .success else {
                    return false
                }
            }

            return true
        }

        return false
    }

    private static func scrollActionName(
        for direction: ScrollDirection,
        availableActions: [String]
    ) -> String? {
        let wantedAction: String
        switch direction {
        case .up:
            wantedAction = "AXScrollUpByPage"
        case .down:
            wantedAction = "AXScrollDownByPage"
        case .left:
            wantedAction = "AXScrollLeftByPage"
        case .right:
            wantedAction = "AXScrollRightByPage"
        }

        return availableActions.first(where: { $0 == wantedAction })
    }

    private static func axActionNames(of element: AXUIElement) -> [String] {
        var value: CFArray?
        let error = AXUIElementCopyActionNames(element, &value)
        guard error == .success else {
            return []
        }

        return (value as? [String]) ?? []
    }

    private static func findScrollableDescendant(
        from root: AXUIElement,
        direction: ScrollDirection
    ) -> AXUIElement? {
        var queue: [AXUIElement] = [root]
        var index = 0
        let maxNodes = 64

        while index < queue.count, index < maxNodes {
            let element = queue[index]
            index += 1

            let actions = axActionNames(of: element)
            if scrollActionName(for: direction, availableActions: actions) != nil {
                return element
            }

            queue.append(contentsOf: axArrayAttribute(kAXChildrenAttribute as CFString, of: element))
        }

        return nil
    }

    private static func axElementAttribute(_ attribute: CFString, of element: AXUIElement) -> AXUIElement? {
        guard let value = rawAXAttribute(attribute, of: element) else {
            return nil
        }

        let cfValue = value as CFTypeRef
        guard CFGetTypeID(cfValue) == AXUIElementGetTypeID() else {
            return nil
        }
        return (cfValue as! AXUIElement)
    }

    private static func axArrayAttribute(_ attribute: CFString, of element: AXUIElement) -> [AXUIElement] {
        guard let value = rawAXAttribute(attribute, of: element) else {
            return []
        }

        return (value as? [AXUIElement]) ?? []
    }

    private static func cgPointAttribute(_ attribute: CFString, of element: AXUIElement) -> CGPoint? {
        guard let value = rawAXAttribute(attribute, of: element) else {
            return nil
        }

        let axValue = value as! AXValue
        guard AXValueGetType(axValue) == .cgPoint else {
            return nil
        }

        var point = CGPoint.zero
        guard AXValueGetValue(axValue, .cgPoint, &point) else {
            return nil
        }

        return point
    }

    private static func cgSizeAttribute(_ attribute: CFString, of element: AXUIElement) -> CGSize? {
        guard let value = rawAXAttribute(attribute, of: element) else {
            return nil
        }

        let axValue = value as! AXValue
        guard AXValueGetType(axValue) == .cgSize else {
            return nil
        }

        var size = CGSize.zero
        guard AXValueGetValue(axValue, .cgSize, &size) else {
            return nil
        }

        return size
    }

    private static func rawAXAttribute(_ attribute: CFString, of element: AXUIElement) -> Any? {
        var value: CFTypeRef?
        let error = AXUIElementCopyAttributeValue(element, attribute, &value)
        guard error == .success else {
            return nil
        }

        return value
    }

    private static func requireRunningApp(pid: pid_t) throws -> NSRunningApplication {
        guard let app = NSRunningApplication(processIdentifier: pid) else {
            throw ComputerUseCoreError.processNotFound(pid)
        }
        return app
    }
}
