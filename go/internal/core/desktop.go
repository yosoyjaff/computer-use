package core

import (
	"crypto/rand"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type DesktopMode string

const (
	DesktopShared    DesktopMode = "shared"
	DesktopExclusive DesktopMode = "exclusive"
)

type CursorPosition struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type DesktopSessionStatus struct {
	Active                     bool            `json:"active"`
	SessionID                  *string         `json:"sessionID,omitempty"`
	Mode                       *DesktopMode    `json:"mode,omitempty"`
	AcquiredAt                 *Date           `json:"acquiredAt,omitempty"`
	FrontmostPIDAtAcquire      *int32          `json:"frontmostPIDAtAcquire,omitempty"`
	FrontmostAppAtAcquire      *string         `json:"frontmostAppAtAcquire,omitempty"`
	FrontmostBundleIDAtAcquire *string         `json:"frontmostBundleIDAtAcquire,omitempty"`
	CurrentFrontmostPID        *int32          `json:"currentFrontmostPID,omitempty"`
	CurrentFrontmostApp        *string         `json:"currentFrontmostApp,omitempty"`
	CurrentFrontmostBundleID   *string         `json:"currentFrontmostBundleID,omitempty"`
	ActionBudget               *int            `json:"actionBudget,omitempty"`
	ActionsUsed                int             `json:"actionsUsed"`
	Interrupted                bool            `json:"interrupted"`
	InterruptionReason         *string         `json:"interruptionReason,omitempty"`
	CursorAtAcquire            *CursorPosition `json:"cursorAtAcquire,omitempty"`
	CurrentCursor              CursorPosition  `json:"currentCursor"`
	CursorMovedDistance        float64         `json:"cursorMovedDistance"`
	ExternalExclusiveLock      bool            `json:"externalExclusiveLock"`
	LockPath                   *string         `json:"lockPath,omitempty"`
}

// DesktopProbe is what the session manager needs from the platform.
type DesktopProbe interface {
	Frontmost() FrontmostAppState
	// Cursor returns the visible pointer position, or false when the platform
	// does not expose it (for example on Wayland).
	Cursor() (Point, bool)
}

type desktopState struct {
	sessionID       string
	mode            DesktopMode
	acquiredAt      Date
	frontAtAcquire  FrontmostAppState
	cursorAtAcquire CursorPosition
	cursorKnown     bool
	actionBudget    *int
	actionsUsed     int
	interrupted     bool
	reason          *string
	lock            *fileLock
}

// DesktopSessions mirrors DesktopSessionManager from the Swift server: an
// advisory or exclusive cross-process lock plus interruption detection.
type DesktopSessions struct {
	mu    sync.Mutex
	probe DesktopProbe
	state *desktopState
}

func NewDesktopSessions(probe DesktopProbe) *DesktopSessions {
	return &DesktopSessions{probe: probe}
}

func lockPath() string { return filepath.Join(CacheDir(), "desktop-session.lock") }

func (d *DesktopSessions) Acquire(mode DesktopMode, budget *int) (DesktopSessionStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state != nil {
		d.releaseLocked()
	}
	path := lockPath()
	lk, err := openLock(path)
	if err != nil {
		return DesktopSessionStatus{}, Errf("Failed to open the Computer Use desktop lock file at %s.", path)
	}
	if err := lk.lock(mode == DesktopExclusive); err != nil {
		lk.close()
		if err == errWouldBlock {
			return DesktopSessionStatus{}, Errf("Could not acquire a %s desktop session because another Computer Use process already holds the desktop lock.", mode)
		}
		return DesktopSessionStatus{}, Errf("Failed to acquire the Computer Use desktop lock (%v).", err)
	}
	cur, known := d.cursor()
	d.state = &desktopState{
		sessionID:       newUUID(),
		mode:            mode,
		acquiredAt:      Now(),
		frontAtAcquire:  d.probe.Frontmost(),
		cursorAtAcquire: cur,
		cursorKnown:     known,
		actionBudget:    budget,
		lock:            lk,
	}
	return d.statusLocked(), nil
}

func (d *DesktopSessions) Release() DesktopSessionStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.releaseLocked()
	return d.statusLocked()
}

func (d *DesktopSessions) Status() DesktopSessionStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.statusLocked()
}

// RecordMutation enforces locks, budgets and interruption before a mutating tool runs.
func (d *DesktopSessions) RecordMutation(tool string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state == nil {
		if held, _ := externalExclusiveLock(); held {
			return Errf("Desktop session is exclusively locked by another Computer Use process. Release that session before %s.", tool)
		}
		return nil
	}
	s := d.state
	if s.actionBudget != nil && s.actionsUsed >= *s.actionBudget {
		return Errf("Desktop session action budget exceeded (%d). Release or reacquire the desktop session.", *s.actionBudget)
	}
	if s.mode == DesktopExclusive {
		interrupted, reason := d.interruption(s)
		s.interrupted, s.reason = interrupted, reason
		if interrupted {
			r := "unknown reason"
			if reason != nil {
				r = *reason
			}
			return Errf("Desktop session interrupted before %s: %s.", tool, r)
		}
	}
	s.actionsUsed++
	return nil
}

func (d *DesktopSessions) releaseLocked() {
	if d.state == nil {
		return
	}
	d.state.lock.unlock()
	d.state.lock.close()
	d.state = nil
}

func (d *DesktopSessions) cursor() (CursorPosition, bool) {
	p, ok := d.probe.Cursor()
	return CursorPosition{X: p.X, Y: p.Y}, ok
}

func (d *DesktopSessions) statusLocked() DesktopSessionStatus {
	front := d.probe.Frontmost()
	cur, _ := d.cursor()
	st := DesktopSessionStatus{
		CurrentFrontmostPID:      front.PID,
		CurrentFrontmostApp:      front.LocalizedName,
		CurrentFrontmostBundleID: front.BundleIdentifier,
		CurrentCursor:            cur,
	}
	if d.state == nil {
		held, path := externalExclusiveLock()
		st.ExternalExclusiveLock = held
		st.LockPath = &path
		return st
	}
	s := d.state
	interrupted, reason := d.interruption(s)
	at := s.acquiredAt
	mode := s.mode
	path := lockPath()
	st.Active = true
	st.SessionID = &s.sessionID
	st.Mode = &mode
	st.AcquiredAt = &at
	st.FrontmostPIDAtAcquire = s.frontAtAcquire.PID
	st.FrontmostAppAtAcquire = s.frontAtAcquire.LocalizedName
	st.FrontmostBundleIDAtAcquire = s.frontAtAcquire.BundleIdentifier
	st.ActionBudget = s.actionBudget
	st.ActionsUsed = s.actionsUsed
	st.Interrupted = interrupted
	st.InterruptionReason = reason
	c := s.cursorAtAcquire
	st.CursorAtAcquire = &c
	st.CursorMovedDistance = distance(c, cur)
	st.LockPath = &path
	return st
}

func (d *DesktopSessions) interruption(s *desktopState) (bool, *string) {
	if s.mode != DesktopExclusive {
		return s.interrupted, s.reason
	}
	front := d.probe.Frontmost()
	if s.frontAtAcquire.PID != nil && front.PID != nil && *front.PID != *s.frontAtAcquire.PID {
		r := fmt.Sprintf("frontmost app changed from PID=%d to PID=%d", *s.frontAtAcquire.PID, *front.PID)
		return true, &r
	}
	if s.cursorKnown {
		if cur, ok := d.cursor(); ok {
			if dist := distance(s.cursorAtAcquire, cur); dist > 24 {
				r := fmt.Sprintf("visible cursor moved by %dpt", int(dist))
				return true, &r
			}
		}
	}
	return s.interrupted, s.reason
}

func distance(a, b CursorPosition) float64 {
	return math.Hypot(b.X-a.X, b.Y-a.Y)
}

func externalExclusiveLock() (bool, string) {
	path := lockPath()
	lk, err := openLock(path)
	if err != nil {
		return false, path
	}
	defer lk.close()
	if err := lk.lock(false); err != nil {
		return err == errWouldBlock, path
	}
	lk.unlock()
	return false, path
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]))
}

// ensure the lock directory exists before opening.
func ensureDir(path string) error { return os.MkdirAll(filepath.Dir(path), 0o700) }
