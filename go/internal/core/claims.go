package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Each MCP client runs its own server process, so one process is one agent.
// Agents claim apps or windows so several of them can work side by side; the
// claims mirror Sources/ComputerUseCore/WindowClaims.swift.

var (
	agentMu   sync.Mutex
	agentName string
)

// AgentName is the display name of this server process's agent.
func AgentName() string {
	agentMu.Lock()
	defer agentMu.Unlock()
	if agentName != "" {
		return agentName
	}
	if env := strings.TrimSpace(os.Getenv("COMPUTER_USE_AGENT")); env != "" {
		return env
	}
	return fmt.Sprintf("agent-%d", os.Getpid())
}

func SetAgentName(name string) {
	agentMu.Lock()
	defer agentMu.Unlock()
	agentName = strings.TrimSpace(name)
}

type WindowClaim struct {
	Agent            string  `json:"agent"`
	ServerPID        int32   `json:"serverPID"`
	TargetPID        int32   `json:"targetPID"`
	AppName          *string `json:"appName,omitempty"`
	WindowID         *uint32 `json:"windowID,omitempty"` // nil: the whole app
	WindowTitle      *string `json:"windowTitle,omitempty"`
	ClaimedAt        Date    `json:"claimedAt"`
	OwnedByThisAgent bool    `json:"ownedByThisAgent"`
}

// Claims holds this process's leases. A lease is a lock file held for as long
// as the agent lives (the OS drops it when the process exits) plus a JSON
// sidecar describing it, since Windows locks forbid reading the locked file.
type Claims struct {
	mu    sync.Mutex
	owned map[string]*fileLock
}

func NewClaims() *Claims { return &Claims{owned: map[string]*fileLock{}} }

func claimsDir() string {
	dir := filepath.Join(CacheDir(), "claims")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func claimBase(targetPID int32, windowID *uint32) string {
	w := "app"
	if windowID != nil {
		w = fmt.Sprint(*windowID)
	}
	return filepath.Join(claimsDir(), fmt.Sprintf("%d-%s", targetPID, w))
}

// Claim leases an app (windowID nil) or one of its windows for this agent.
func (c *Claims) Claim(targetPID int32, windowID *uint32, appName, windowTitle *string) (WindowClaim, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	base := claimBase(targetPID, windowID)
	if _, ok := c.owned[base]; !ok {
		if other := c.foreignLocked(targetPID, windowID); other != nil {
			return WindowClaim{}, claimConflict(*other, "claim it")
		}
		lk, err := openLock(base + ".lock")
		if err != nil {
			return WindowClaim{}, Errf("Failed to open claim file at %s.lock.", base)
		}
		if err := lk.lock(true); err != nil {
			lk.close()
			return WindowClaim{}, Errf("Another agent just claimed this target. Call desktop_status to see who owns it.")
		}
		// A concurrent stale-lease sweep may have removed the file between open
		// and lock; only keep the lock if it is still the file on disk.
		held, err1 := lk.f.Stat()
		disk, err2 := os.Stat(base + ".lock")
		if err1 != nil || err2 != nil || !os.SameFile(held, disk) {
			lk.unlock()
			lk.close()
			return WindowClaim{}, Errf("Claim file changed while claiming; retry acquire_desktop.")
		}
		c.owned[base] = lk
	}
	rec := WindowClaim{
		Agent: AgentName(), ServerPID: int32(os.Getpid()), TargetPID: targetPID,
		AppName: appName, WindowID: windowID, WindowTitle: windowTitle, ClaimedAt: Now(),
	}
	data, _ := json.Marshal(rec)
	if err := WriteFileAtomic(base+".json", data); err != nil {
		return WindowClaim{}, Errf("Failed to record claim: %v", err)
	}
	rec.OwnedByThisAgent = true
	return rec, nil
}

func (c *Claims) ReleaseAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for base, lk := range c.owned {
		_ = os.Remove(base + ".json")
		lk.unlock()
		lk.close()
		_ = os.Remove(base + ".lock")
	}
	c.owned = map[string]*fileLock{}
}

// RequireAccess fails when another live agent owns the app, or owns windowID.
// Callers pass the window the action lands in (the app's front window for keys).
func (c *Claims) RequireAccess(targetPID int32, windowID *uint32, tool string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if other := c.foreignLocked(targetPID, windowID); other != nil {
		return claimConflict(*other, tool)
	}
	return nil
}

func (c *Claims) All() []WindowClaim {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.liveLocked()
}

func (c *Claims) foreignLocked(targetPID int32, windowID *uint32) *WindowClaim {
	for _, rec := range c.liveLocked() {
		if rec.OwnedByThisAgent || rec.TargetPID != targetPID {
			continue
		}
		if rec.WindowID == nil || (windowID != nil && *rec.WindowID == *windowID) {
			r := rec
			return &r
		}
	}
	return nil
}

func (c *Claims) liveLocked() []WindowClaim {
	matches, _ := filepath.Glob(filepath.Join(claimsDir(), "*.lock"))
	var out []WindowClaim
	for _, lockPath := range matches {
		base := strings.TrimSuffix(lockPath, ".lock")
		_, mine := c.owned[base]
		if !mine && !leaseHeld(lockPath) {
			// The owning agent exited: clean up its lease.
			_ = os.Remove(base + ".json")
			_ = os.Remove(lockPath)
			continue
		}
		data, err := os.ReadFile(base + ".json")
		if err != nil {
			continue
		}
		var rec WindowClaim
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		rec.OwnedByThisAgent = mine
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		return time.Time(out[i].ClaimedAt).Before(time.Time(out[j].ClaimedAt))
	})
	return out
}

func leaseHeld(path string) bool {
	lk, err := openLock(path)
	if err != nil {
		return true // cannot tell: assume it is held
	}
	defer lk.close()
	if err := lk.lock(false); err != nil {
		return err == errWouldBlock
	}
	lk.unlock()
	return false
}

func claimConflict(rec WindowClaim, action string) error {
	app := fmt.Sprintf("PID=%d", rec.TargetPID)
	if rec.AppName != nil {
		app = *rec.AppName
	}
	target := app
	if rec.WindowID != nil {
		target = fmt.Sprintf("window %d", *rec.WindowID)
		if rec.WindowTitle != nil && *rec.WindowTitle != "" {
			target += fmt.Sprintf(" '%s'", *rec.WindowTitle)
		}
		target += " of " + app
	}
	return Errf("Cannot %s: %s is claimed by agent '%s'. Work in another window (open a new one and claim it with acquire_desktop) or wait until that agent releases it.", action, target, rec.Agent)
}
