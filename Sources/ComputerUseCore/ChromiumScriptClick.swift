import AppKit
import CoreGraphics
import Foundation

/// Clicks inside a background Chromium browser window without activating it.
///
/// Chromium drops synthetic mouse events while it is not the active app, and it does not
/// expose most page content through Accessibility, so neither event injection nor AXPress
/// reaches the page. Chromium's AppleScript `execute javascript` does: it runs in the tab
/// whatever app is in front. This finds the element under the screen point in the window's
/// active tab and replays pointer, mouse and click events on it (and focuses it).
///
/// Needs View > Developer > "Allow JavaScript from Apple Events" in the browser; when it
/// is off, or anything else fails, `click` returns nil and the caller falls back.
public enum ChromiumScriptClick {
    public struct Result {
        public let element: String
    }

    public static func click(
        app: NSRunningApplication,
        windowID: CGWindowID,
        at point: CGPoint,
        button: MouseButton,
        clickCount: Int
    ) -> Result? {
        guard let bundleID = app.bundleIdentifier,
              let info = windowInfo(windowID),
              let bounds = info.bounds else { return nil }

        let js = script(
            pointX: point.x, pointY: point.y,
            windowLeft: bounds.minX, windowTop: bounds.minY,
            button: button, clickCount: max(1, clickCount)
        )
        let left = Int(bounds.minX.rounded()), top = Int(bounds.minY.rounded())
        let right = Int(bounds.maxX.rounded()), bottom = Int(bounds.maxY.rounded())
        let titleTest = info.title.map { " and name of w is \"\(appleScriptEscape($0))\"" } ?? ""
        let source = """
        tell application id "\(bundleID)"
            repeat with w in windows
                set b to bounds of w
                if (item 1 of b) is \(left) and (item 2 of b) is \(top) and (item 3 of b) is \(right) and (item 4 of b) is \(bottom)\(titleTest) then
                    return execute (active tab of w) javascript "\(appleScriptEscape(js))"
                end if
            end repeat
            return "nowindow"
        end tell
        """

        let output = runOsascript(source)
        if ProcessInfo.processInfo.environment["CU_DEBUG_SCRIPT_CLICK"] != nil {
            FileHandle.standardError.write("ChromiumScriptClick: \(output ?? "nil")\n".data(using: .utf8)!)
        }
        guard let output, !output.isEmpty,
              output != "nowindow", output != "none", !output.hasPrefix("error") else { return nil }
        return Result(element: output)
    }

    // MARK: - Internals

    private static func script(
        pointX: CGFloat, pointY: CGFloat,
        windowLeft: CGFloat, windowTop: CGFloat,
        button: MouseButton, clickCount: Int
    ) -> String {
        let buttonCode: Int
        switch button {
        case .left: buttonCode = 0
        case .middle: buttonCode = 1
        case .right: buttonCode = 2
        }
        return """
        (function(){try{
        var x=\(pointX)-(\(windowLeft))-(outerWidth-innerWidth), y=\(pointY)-(\(windowTop))-(outerHeight-innerHeight);
        var win=window, el=document.elementFromPoint(x,y);
        if(!el) return 'none';
        while(el && (el.tagName==='IFRAME'||el.tagName==='FRAME')){
          try{var r=el.getBoundingClientRect(); var d=el.contentDocument; if(!d) break;
            x-=r.left; y-=r.top; var inner=d.elementFromPoint(x,y); if(!inner) break; win=d.defaultView; el=inner;}catch(e){break}
        }
        var B=\(buttonCode), N=\(clickCount);
        var o={bubbles:true,cancelable:true,composed:true,view:win,clientX:x,clientY:y,screenX:\(pointX),screenY:\(pointY),button:B,buttons:B===2?2:(B===1?4:1),pointerId:1,pointerType:'mouse',isPrimary:true};
        var f=el.closest('input,textarea,select,button,a[href],[tabindex],[contenteditable=""],[contenteditable=true]');
        for(var i=1;i<=N;i++){
          o.detail=i;
          el.dispatchEvent(new win.PointerEvent('pointerdown',o));
          el.dispatchEvent(new win.MouseEvent('mousedown',o));
          if(i===1 && f && f.focus) f.focus();
          o.buttons=0;
          el.dispatchEvent(new win.PointerEvent('pointerup',o));
          el.dispatchEvent(new win.MouseEvent('mouseup',o));
          if(B===0) el.dispatchEvent(new win.MouseEvent('click',o));
          else if(B===1) el.dispatchEvent(new win.MouseEvent('auxclick',o));
          o.buttons=B===2?2:(B===1?4:1);
        }
        if(B===0 && N===2) el.dispatchEvent(new win.MouseEvent('dblclick',o));
        if(B===2) el.dispatchEvent(new win.MouseEvent('contextmenu',o));
        var t=el.tagName.toLowerCase();
        if(el.id) t+='#'+el.id;
        var label=(el.getAttribute('aria-label')||el.placeholder||el.innerText||'').trim().slice(0,40);
        return t+(label?' \\u201c'+label.replace(/\\s+/g,' ')+'\\u201d':'');
        }catch(e){return 'error '+e.message}})()
        """
    }

    private static func windowInfo(_ windowID: CGWindowID) -> (bounds: CGRect?, title: String?)? {
        guard let list = CGWindowListCopyWindowInfo([.optionIncludingWindow], windowID) as? [[String: Any]],
              let info = list.first else { return nil }
        var rect = CGRect.zero
        let bounds = (info[kCGWindowBounds as String] as? NSDictionary)
            .flatMap { CGRectMakeWithDictionaryRepresentation($0, &rect) ? rect : nil }
        let title = (info[kCGWindowName as String] as? String).flatMap { $0.isEmpty ? nil : $0 }
        return (bounds, title)
    }

    private static func appleScriptEscape(_ text: String) -> String {
        text.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
    }

    /// Runs through /usr/bin/osascript so the Automation permission is the one the
    /// host terminal or app already holds for controlling the browser.
    private static func runOsascript(_ source: String) -> String? {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
        process.arguments = ["-e", source]
        let output = Pipe()
        process.standardOutput = output
        process.standardError = Pipe()
        do { try process.run() } catch { return nil }
        let deadline = Date().addingTimeInterval(5)
        while process.isRunning && Date() < deadline { Thread.sleep(forTimeInterval: 0.02) }
        if process.isRunning { process.terminate(); return nil }
        guard process.terminationStatus == 0 else { return nil }
        let data = output.fileHandleForReading.readDataToEndOfFile()
        return String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
