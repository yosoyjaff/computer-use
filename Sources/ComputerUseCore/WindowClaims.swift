import AppKit
import Darwin
import Foundation

/// Identity of the agent a tool call acts for. Usually each MCP client runs its own
/// server process, but subagents of one client share it, so a call may name its agent
/// (`agent` argument); otherwise the name given to the last acquire_desktop is used.
public enum AgentIdentity {
    private static let lock = NSLock()
    private static var overrideName: String?
    private static var callName: String?

    public static var name: String {
        lock.lock()
        defer { lock.unlock() }
        if let callName { return callName }
        if let overrideName { return overrideName }
        if let env = ProcessInfo.processInfo.environment["COMPUTER_USE_AGENT"],
           !env.trimmingCharacters(in: .whitespaces).isEmpty {
            return env
        }
        return "agent-\(getpid())"
    }

    /// Sets the agent for the tool call being handled (nil to clear when it ends).
    public static func setCallName(_ name: String?) {
        lock.lock()
        defer { lock.unlock() }
        let trimmed = name?.trimmingCharacters(in: .whitespacesAndNewlines)
        callName = (trimmed?.isEmpty ?? true) ? nil : trimmed
    }

    public static func setName(_ name: String?) {
        lock.lock()
        defer { lock.unlock() }
        let trimmed = name?.trimmingCharacters(in: .whitespacesAndNewlines)
        overrideName = (trimmed?.isEmpty ?? true) ? nil : trimmed
    }

    /// Stable hue in 0...1 derived from the agent name, so every agent's cursor
    /// gets its own color and keeps it across restarts.
    public static func hue(for name: String) -> CGFloat {
        var hash: UInt32 = 2_166_136_261
        for byte in name.utf8 {
            hash = (hash ^ UInt32(byte)) &* 16_777_619
        }
        return CGFloat(hash % 360) / 360
    }

    public static var hue: CGFloat { hue(for: name) }
}

public struct WindowClaim: Codable {
    public let agent: String
    public let serverPID: Int32
    public let targetPID: Int32
    public let appName: String?
    /// nil means the whole app is claimed.
    public let windowID: UInt32?
    public let windowTitle: String?
    public let claimedAt: Date
    public let ownedByThisAgent: Bool
}

/// Cross-process leases on apps/windows so several agents can work side by side
/// without stepping on each other. Each lease is a file held with `flock`, so it
/// disappears automatically when the owning agent process exits.
public enum WindowClaims {
    private struct Record: Codable {
        let agent: String
        let serverPID: Int32
        let targetPID: Int32
        let appName: String?
        let windowID: UInt32?
        let windowTitle: String?
        let claimedAt: Date
    }

    private static let lock = NSLock()
    /// File path -> open, locked descriptor for leases this process owns.
    private static var owned: [String: Int32] = [:]

    // MARK: - Claiming

    @discardableResult
    public static func claim(targetPID: pid_t, windowID: CGWindowID?) throws -> WindowClaim {
        lock.lock()
        defer { lock.unlock() }

        let path = claimURL(targetPID: targetPID, windowID: windowID).path
        if owned[path] != nil, let current = recordAt(path), current.agent != AgentIdentity.name {
            throw conflict(current, action: "claim it")
        }
        if owned[path] == nil {
            if let other = foreignClaimLocked(targetPID: targetPID, windowID: windowID) {
                throw conflict(other, action: "claim it")
            }
            var acquired: Int32?
            for _ in 0..<3 {
                let fd = try openFile(path)
                guard flock(fd, LOCK_EX | LOCK_NB) == 0 else {
                    close(fd)
                    throw ComputerUseCoreError.desktopSessionConflict(
                        "Another agent just claimed this \(windowID == nil ? "app" : "window"). Call desktop_status to see who owns it."
                    )
                }
                // A concurrent stale-lease sweep may have unlinked the file between
                // open and flock; only keep the lock if it is still the file on disk.
                var held = stat(), onDisk = stat()
                if fstat(fd, &held) == 0, stat(path, &onDisk) == 0,
                   held.st_ino == onDisk.st_ino, held.st_dev == onDisk.st_dev {
                    acquired = fd
                    break
                }
                flock(fd, LOCK_UN)
                close(fd)
            }
            guard let acquired else {
                throw ComputerUseCoreError.desktopSessionConflict("Could not create a stable claim file at \(path).")
            }
            owned[path] = acquired
        }

        let app = NSRunningApplication(processIdentifier: targetPID)
        let record = Record(
            agent: AgentIdentity.name,
            serverPID: getpid(),
            targetPID: targetPID,
            appName: app?.localizedName,
            windowID: windowID,
            windowTitle: windowID.flatMap(windowTitle(for:)),
            claimedAt: Date()
        )
        if let fd = owned[path], let data = try? JSONEncoder().encode(record) {
            ftruncate(fd, 0)
            _ = data.withUnsafeBytes { pwrite(fd, $0.baseAddress, data.count, 0) }
        }
        return publicClaim(record)
    }

    /// Releases every claim of the current agent (other agents sharing this process keep theirs).
    public static func releaseAll() {
        lock.lock()
        defer { lock.unlock() }
        let me = AgentIdentity.name
        for (path, fd) in owned {
            if let record = recordAt(path), record.agent != me { continue }
            unlink(path)
            flock(fd, LOCK_UN)
            close(fd)
            owned[path] = nil
        }
    }

    private static func recordAt(_ path: String) -> Record? {
        guard let data = FileManager.default.contents(atPath: path) else { return nil }
        return try? JSONDecoder().decode(Record.self, from: data)
    }

    // MARK: - Enforcement

    /// Throws when another live agent owns the target. `windowID` is the window
    /// the action lands in; nil for app-level input (keys, text), which goes to
    /// the app's frontmost window.
    public static func requireAccess(targetPID: pid_t, windowID: CGWindowID?, tool: String) throws {
        lock.lock()
        defer { lock.unlock() }
        let effectiveWindow = windowID ?? frontWindowID(for: targetPID)
        if let other = foreignClaimLocked(targetPID: targetPID, windowID: effectiveWindow) {
            throw conflict(other, action: tool)
        }
    }

    /// Convenience for tools that know a screen point instead of a window.
    public static func requireAccess(targetPID: pid_t, at point: CGPoint?, tool: String) throws {
        let windowID = point.flatMap { InputInjector.windowID(for: targetPID, at: $0, exact: true) }
        try requireAccess(targetPID: targetPID, windowID: windowID, tool: tool)
    }

    // MARK: - Inspection

    public static func all() -> [WindowClaim] {
        lock.lock()
        defer { lock.unlock() }
        return liveRecordsLocked().map(publicClaim)
    }

    /// The single window this agent has claimed in `targetPID`, if any.
    public static func ownClaimedWindow(targetPID: pid_t) -> CGWindowID? {
        all().first { $0.ownedByThisAgent && $0.targetPID == targetPID && $0.windowID != nil }?.windowID
    }

    public static func liveAgentNames() -> Set<String> {
        Set(all().map(\.agent))
    }

    // MARK: - Internals

    private static func foreignClaimLocked(targetPID: pid_t, windowID: CGWindowID?) -> Record? {
        let me = getpid()
        return liveRecordsLocked().first { record in
            let mine = record.serverPID == me && record.agent == AgentIdentity.name
            guard !mine, record.targetPID == targetPID else { return false }
            if record.windowID == nil { return true } // whole app claimed
            return windowID != nil && record.windowID == windowID
        }
    }

    private static func liveRecordsLocked() -> [Record] {
        let directory = claimsDirectory()
        guard let names = try? FileManager.default.contentsOfDirectory(atPath: directory.path) else {
            return []
        }
        var records: [Record] = []
        for name in names where name.hasSuffix(".claim") {
            let path = directory.appendingPathComponent(name).path
            if owned[path] != nil {
                if let data = FileManager.default.contents(atPath: path),
                   let record = try? JSONDecoder().decode(Record.self, from: data) {
                    records.append(record)
                }
                continue
            }
            guard let fd = try? openFile(path) else { continue }
            defer { close(fd) }
            if flock(fd, LOCK_SH | LOCK_NB) == 0 {
                // Nobody holds it: the owning agent exited. Clean up.
                flock(fd, LOCK_UN)
                unlink(path)
                continue
            }
            if let data = FileManager.default.contents(atPath: path),
               let record = try? JSONDecoder().decode(Record.self, from: data),
               kill(record.serverPID, 0) == 0 || errno == EPERM {
                if let targetApp = NSRunningApplication(processIdentifier: record.targetPID), !targetApp.isTerminated {
                    records.append(record)
                }
            }
        }
        return records.sorted { $0.claimedAt < $1.claimedAt }
    }

    private static func conflict(_ record: Record, action: String) -> ComputerUseCoreError {
        let target: String
        if let windowID = record.windowID {
            target = "window \(windowID)\(record.windowTitle.map { " '\($0)'" } ?? "") of \(record.appName ?? "PID=\(record.targetPID)")"
        } else {
            target = record.appName ?? "PID=\(record.targetPID)"
        }
        return .desktopSessionConflict(
            "Cannot \(action): \(target) is claimed by agent '\(record.agent)'. Work in another window (open a new one and claim it with acquire_desktop) or wait until that agent releases it."
        )
    }

    private static func publicClaim(_ record: Record) -> WindowClaim {
        WindowClaim(
            agent: record.agent,
            serverPID: record.serverPID,
            targetPID: record.targetPID,
            appName: record.appName,
            windowID: record.windowID,
            windowTitle: record.windowTitle,
            claimedAt: record.claimedAt,
            ownedByThisAgent: record.serverPID == getpid() && record.agent == AgentIdentity.name
        )
    }

    public static func frontWindowID(for pid: pid_t) -> CGWindowID? {
        guard let infos = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
            return nil
        }
        for info in infos where (info[kCGWindowOwnerPID as String] as? Int32) == pid
            && (info[kCGWindowLayer as String] as? Int) == 0 {
            if let number = info[kCGWindowNumber as String] as? Int {
                return CGWindowID(number)
            }
        }
        return nil
    }

    private static func windowTitle(for windowID: CGWindowID) -> String? {
        guard
            let infos = CGWindowListCopyWindowInfo([.optionIncludingWindow], windowID) as? [[String: Any]],
            let title = infos.first?[kCGWindowName as String] as? String,
            !title.isEmpty
        else {
            return nil
        }
        return title
    }

    private static func claimURL(targetPID: pid_t, windowID: CGWindowID?) -> URL {
        claimsDirectory().appendingPathComponent(
            "\(targetPID)-\(windowID.map(String.init) ?? "app").claim",
            isDirectory: false
        )
    }

    private static func claimsDirectory() -> URL {
        let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
        let directory = caches
            .appendingPathComponent("computer-use", isDirectory: true)
            .appendingPathComponent("claims", isDirectory: true)
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        return directory
    }

    private static func openFile(_ path: String) throws -> Int32 {
        let fd = path.withCString { open($0, O_CREAT | O_RDWR, S_IRUSR | S_IWUSR) }
        guard fd >= 0 else {
            throw ComputerUseCoreError.desktopSessionConflict("Failed to open claim file at \(path).")
        }
        return fd
    }
}
