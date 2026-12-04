package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type CursorMode string

const (
	CursorOff               CursorMode = "off"
	CursorScreenshotOverlay CursorMode = "screenshotOverlay"
	CursorDesktopOverlay    CursorMode = "desktopOverlay"
	CursorHybrid            CursorMode = "hybrid"
)

func (m CursorMode) RendersOnScreenshot() bool {
	return m == CursorScreenshotOverlay || m == CursorHybrid
}
func (m CursorMode) RendersOnDesktop() bool { return m == CursorDesktopOverlay || m == CursorHybrid }

type CursorStyle string

const (
	StyleCrosshair    CursorStyle = "crosshair"
	StyleSecondCursor CursorStyle = "secondCursor"
	StyleGhostArrow   CursorStyle = "ghostArrow"
)

func (s CursorStyle) DefaultShowTrail() bool { return s == StyleCrosshair }

type CursorAccuracy string

const (
	AccuracyCoordinate  CursorAccuracy = "coordinate"
	AccuracySemantic    CursorAccuracy = "semantic"
	AccuracyApproximate CursorAccuracy = "approximate"
	AccuracyInferred    CursorAccuracy = "inferred"
)

type CursorConfig struct {
	Mode          CursorMode  `json:"mode"`
	Style         CursorStyle `json:"style"`
	ShowTrail     bool        `json:"showTrail"`
	TrailLimit    int         `json:"trailLimit"`
	MaxAgeSeconds float64     `json:"maxAgeSeconds"`
}

var (
	CodexDemoConfig  = CursorConfig{Mode: CursorHybrid, Style: StyleGhostArrow, ShowTrail: false, TrailLimit: 6, MaxAgeSeconds: 12}
	DebugTraceConfig = CursorConfig{Mode: CursorHybrid, Style: StyleCrosshair, ShowTrail: true, TrailLimit: 12, MaxAgeSeconds: 45}
)

type CursorMark struct {
	PID       int32          `json:"pid"`
	AppName   *string        `json:"appName,omitempty"`
	Point     Point          `json:"point"`
	Kind      string         `json:"kind"`
	Accuracy  CursorAccuracy `json:"accuracy"`
	Timestamp Date           `json:"timestamp"`
}

type CursorStatus struct {
	Config                CursorConfig `json:"config"`
	TrackedAppCount       int          `json:"trackedAppCount"`
	TotalMarkCount        int          `json:"totalMarkCount"`
	DesktopOverlayDriver  string       `json:"desktopOverlayDriver"`
	DesktopOverlayReady   bool         `json:"desktopOverlayReady"`
	DesktopOverlayVisible bool         `json:"desktopOverlayVisible"`
	OverlayHelperRunning  bool         `json:"overlayHelperRunning"`
}

// OverlayRuntime is the live desktop cursor drawn by the platform, if any.
type OverlayRuntime interface {
	Driver() string
	Ready() bool
	Visible() bool
	BeginSession(pid int32)
	EndSession()
	Animate(p Point, style CursorStyle, accuracy CursorAccuracy, kind string, pid int32)
	Pulse()
	Hide()
}

// VirtualCursor keeps the cursor configuration and the recent interaction marks.
type VirtualCursor struct {
	mu      sync.Mutex
	config  CursorConfig
	marks   map[int32][]CursorMark
	overlay OverlayRuntime
}

const storedMarkCap = 64

func NewVirtualCursor(overlay OverlayRuntime) *VirtualCursor {
	v := &VirtualCursor{config: CodexDemoConfig, marks: map[int32][]CursorMark{}, overlay: overlay}
	if data, err := os.ReadFile(v.configPath()); err == nil {
		var c CursorConfig
		if json.Unmarshal(data, &c) == nil && c.Mode != "" && c.TrailLimit > 0 && c.MaxAgeSeconds > 0 {
			if c.Style == "" {
				c.Style = StyleGhostArrow
			}
			v.config = c
		}
	}
	return v
}

func (v *VirtualCursor) configPath() string {
	return filepath.Join(CacheDir(), "virtual-cursor-config.json")
}

func (v *VirtualCursor) statePath() string {
	return filepath.Join(CacheDir(), "virtual-cursor-state.json")
}

func (v *VirtualCursor) Config() CursorConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pruneLocked(time.Now())
	return v.config
}

func (v *VirtualCursor) Status() CursorStatus {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pruneLocked(time.Now())
	return v.statusLocked()
}

type CursorUpdate struct {
	Preset        *string
	Mode          *CursorMode
	Style         *CursorStyle
	ShowTrail     *bool
	TrailLimit    *int
	MaxAgeSeconds *float64
	Clear         bool
}

func (v *VirtualCursor) Update(u CursorUpdate) CursorStatus {
	v.mu.Lock()
	defer v.mu.Unlock()
	next := v.config
	if u.Preset != nil {
		if *u.Preset == "debugTrace" {
			next = DebugTraceConfig
		} else {
			next = CodexDemoConfig
		}
	}
	if u.Mode != nil {
		next.Mode = *u.Mode
	}
	if u.Style != nil {
		next.Style = *u.Style
		if u.ShowTrail != nil {
			next.ShowTrail = *u.ShowTrail
		} else {
			next.ShowTrail = u.Style.DefaultShowTrail()
		}
	}
	if u.ShowTrail != nil {
		next.ShowTrail = *u.ShowTrail
	}
	if u.TrailLimit != nil {
		next.TrailLimit = max(1, *u.TrailLimit)
	}
	if u.MaxAgeSeconds != nil {
		next.MaxAgeSeconds = maxf(1, *u.MaxAgeSeconds)
	}
	v.config = next
	if u.Clear {
		v.marks = map[int32][]CursorMark{}
	}
	now := time.Now()
	v.pruneLocked(now)
	if data, err := json.Marshal(v.config); err == nil {
		_ = WriteFileAtomic(v.configPath(), data)
	}
	v.syncStateLocked(now)
	if !v.config.Mode.RendersOnDesktop() && v.overlay != nil {
		v.overlay.Hide()
	}
	return v.statusLocked()
}

func (v *VirtualCursor) Record(pid int32, appName *string, p Point, kind string, accuracy CursorAccuracy) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	marks := append(v.marks[pid], CursorMark{PID: pid, AppName: appName, Point: p, Kind: kind, Accuracy: accuracy, Timestamp: Date(now)})
	if len(marks) > storedMarkCap {
		marks = marks[len(marks)-storedMarkCap:]
	}
	v.marks[pid] = marks
	v.pruneLocked(now)
	v.syncStateLocked(now)
}

// Animate moves the live desktop overlay if the mode renders on the desktop.
func (v *VirtualCursor) Animate(p Point, accuracy CursorAccuracy, kind string, pid int32) {
	cfg := v.Config()
	if v.overlay == nil || !cfg.Mode.RendersOnDesktop() {
		return
	}
	v.overlay.Animate(p, cfg.Style, accuracy, kind, pid)
}

func (v *VirtualCursor) Pulse() {
	if v.overlay != nil && v.Config().Mode.RendersOnDesktop() {
		v.overlay.Pulse()
	}
}

func (v *VirtualCursor) BeginSession(pid int32) {
	if v.overlay != nil && v.Config().Mode.RendersOnDesktop() {
		v.overlay.BeginSession(pid)
	}
}

func (v *VirtualCursor) EndSession() {
	if v.overlay != nil {
		v.overlay.EndSession()
	}
}

// MarksFor returns the most recent marks for a pid, limited by trailLimit.
func (v *VirtualCursor) MarksFor(pid int32) (CursorConfig, []CursorMark) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pruneLocked(time.Now())
	all := v.marks[pid]
	limit := max(1, v.config.TrailLimit)
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return v.config, append([]CursorMark(nil), all...)
}

func (v *VirtualCursor) statusLocked() CursorStatus {
	total := 0
	for _, m := range v.marks {
		total += len(m)
	}
	st := CursorStatus{
		Config:               v.config,
		TrackedAppCount:      len(v.marks),
		TotalMarkCount:       total,
		DesktopOverlayDriver: "unavailable",
	}
	if v.overlay != nil {
		st.DesktopOverlayDriver = v.overlay.Driver()
		st.DesktopOverlayReady = v.overlay.Ready()
		st.DesktopOverlayVisible = v.overlay.Visible()
	}
	return st
}

func (v *VirtualCursor) pruneLocked(now time.Time) {
	oldest := now.Add(-time.Duration(v.config.MaxAgeSeconds * float64(time.Second)))
	for pid, marks := range v.marks {
		kept := marks[:0]
		for _, m := range marks {
			if !m.Timestamp.Time().Before(oldest) {
				kept = append(kept, m)
			}
		}
		if len(kept) == 0 {
			delete(v.marks, pid)
		} else {
			v.marks[pid] = kept
		}
	}
}

func (v *VirtualCursor) syncStateLocked(now time.Time) {
	byPID := map[string][]CursorMark{}
	for pid, m := range v.marks {
		byPID[strconv.Itoa(int(pid))] = m
	}
	state := map[string]any{"config": v.config, "marksByPID": byPID, "updatedAt": Date(now)}
	if data, err := json.Marshal(state); err == nil {
		_ = WriteFileAtomic(v.statePath(), data)
	}
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// ParseCursorMode and friends validate tool arguments with the Swift error texts.
func ParseCursorMode(s string) (CursorMode, error) {
	switch CursorMode(s) {
	case CursorOff, CursorScreenshotOverlay, CursorDesktopOverlay, CursorHybrid:
		return CursorMode(s), nil
	}
	return "", ErrInvalidArgument("mode must be 'off', 'screenshotOverlay', 'desktopOverlay', or 'hybrid'.")
}

func ParseCursorStyle(s string) (CursorStyle, error) {
	switch CursorStyle(s) {
	case StyleCrosshair, StyleSecondCursor, StyleGhostArrow:
		return CursorStyle(s), nil
	}
	return "", ErrInvalidArgument("style must be 'crosshair', 'secondCursor', or 'ghostArrow'.")
}

func ParseCursorPreset(s string) (string, error) {
	if s == "codexDemo" || s == "debugTrace" {
		return s, nil
	}
	return "", ErrInvalidArgument("preset must be 'codexDemo' or 'debugTrace'.")
}

// AccuracyForKind mirrors VirtualCursorAccuracy.fallback in Swift.
func AccuracyForKind(kind string) CursorAccuracy {
	k := strings.ToLower(kind)
	switch {
	case strings.Contains(k, "type"), strings.Contains(k, "press_key"), strings.Contains(k, "set_value"):
		return AccuracyInferred
	case strings.Contains(k, "click.element"), strings.Contains(k, "perform_action"):
		return AccuracySemantic
	}
	return AccuracyCoordinate
}
