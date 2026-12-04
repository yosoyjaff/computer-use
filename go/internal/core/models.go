// Package core holds the platform-neutral logic of the Computer Use MCP server:
// data models, snapshot formatting, sessions, allowlist and virtual cursor state.
// JSON field names mirror the Swift macOS server so every client sees one contract.
package core

import (
	"encoding/json"
	"strconv"
	"time"
)

// appleEpoch is the reference date used by Swift's default JSONEncoder for Date
// values. Encoding dates the same way keeps structuredContent identical.
var appleEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// Date encodes as seconds since 2001-01-01, like Swift's Date Codable default.
type Date time.Time

func Now() Date { return Date(time.Now()) }

func (d Date) Time() time.Time { return time.Time(d) }

func (d Date) MarshalJSON() ([]byte, error) {
	secs := time.Time(d).Sub(appleEpoch).Seconds()
	return []byte(strconv.FormatFloat(secs, 'f', -1, 64)), nil
}

func (d *Date) UnmarshalJSON(b []byte) error {
	var secs float64
	if err := json.Unmarshal(b, &secs); err != nil {
		return err
	}
	*d = Date(appleEpoch.Add(time.Duration(secs * float64(time.Second))))
	return nil
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (r Rect) Center() Point { return Point{X: r.X + r.Width/2, Y: r.Y + r.Height/2} }

func (r Rect) Empty() bool { return r.Width <= 0 || r.Height <= 0 }

func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.Width && p.Y < r.Y+r.Height
}

// Element is one node of a flattened accessibility snapshot.
type Element struct {
	Index              int      `json:"index"`
	Depth              int      `json:"depth"`
	Role               *string  `json:"role,omitempty"`
	Title              *string  `json:"title,omitempty"`
	Value              *string  `json:"value,omitempty"`
	ElementDescription *string  `json:"elementDescription,omitempty"`
	Identifier         *string  `json:"identifier,omitempty"`
	Enabled            *bool    `json:"enabled,omitempty"`
	Settable           bool     `json:"settable"`
	Actions            []string `json:"actions"`
	Frame              *Rect    `json:"frame,omitempty"`
	WindowIndex        int      `json:"windowIndex"`
	Path               []int    `json:"path"`
}

func (e Element) RoleOr(def string) string {
	if e.Role != nil {
		return *e.Role
	}
	return def
}

type Snapshot struct {
	App              string    `json:"app"`
	BundleIdentifier *string   `json:"bundleIdentifier,omitempty"`
	PID              int32     `json:"pid"`
	Revision         string    `json:"revision"`
	Timestamp        Date      `json:"timestamp"`
	WindowTitle      *string   `json:"windowTitle,omitempty"`
	Elements         []Element `json:"elements"`
	ElementCount     int       `json:"elementCount"`
	FormattedTree    string    `json:"-"`
}

type AppInfo struct {
	PID                 int32   `json:"pid"`
	LocalizedName       *string `json:"localizedName,omitempty"`
	BundleIdentifier    *string `json:"bundleIdentifier,omitempty"`
	ActivationPolicy    string  `json:"activationPolicy"`
	IsActive            bool    `json:"isActive"`
	IsHidden            bool    `json:"isHidden"`
	IsFinishedLaunching bool    `json:"isFinishedLaunching"`
	// LaunchDate is used only for the list_apps text rendering.
	LaunchDate *time.Time `json:"-"`
}

func (a AppInfo) Name() string {
	if a.LocalizedName != nil {
		return *a.LocalizedName
	}
	if a.BundleIdentifier != nil {
		return *a.BundleIdentifier
	}
	return "PID=" + strconv.Itoa(int(a.PID))
}

type FrontmostAppState struct {
	PID              *int32  `json:"pid,omitempty"`
	LocalizedName    *string `json:"localizedName,omitempty"`
	BundleIdentifier *string `json:"bundleIdentifier,omitempty"`
}

type PermissionStatus struct {
	AccessibilityTrusted   bool `json:"accessibilityTrusted"`
	ScreenRecordingTrusted bool `json:"screenRecordingTrusted"`
}

type WindowInfo struct {
	WindowID         uint32  `json:"windowID"`
	PID              int32   `json:"pid"`
	AppName          *string `json:"appName,omitempty"`
	BundleIdentifier *string `json:"bundleIdentifier,omitempty"`
	Title            *string `json:"title,omitempty"`
	Frame            Rect    `json:"frame"`
	WindowLayer      int     `json:"windowLayer"`
	IsOnScreen       bool    `json:"isOnScreen"`
	IsActive         bool    `json:"isActive"`
}

type CaptureMetadata struct {
	Window                 WindowInfo `json:"window"`
	RequestedScale         float64    `json:"requestedScale"`
	PointPixelScale        float64    `json:"pointPixelScale"`
	ContentRect            Rect       `json:"contentRect"`
	PixelWidth             int        `json:"pixelWidth"`
	PixelHeight            int        `json:"pixelHeight"`
	CaptureBackend         string     `json:"captureBackend"`
	VirtualCursorApplied   bool       `json:"virtualCursorApplied"`
	VirtualCursorMarkCount int        `json:"virtualCursorMarkCount"`
}

type Capture struct {
	Metadata CaptureMetadata
	PNG      []byte
}

type UIElementInfo struct {
	PID                int32    `json:"pid"`
	AppName            *string  `json:"appName,omitempty"`
	WindowIndex        int      `json:"windowIndex"`
	WindowTitle        *string  `json:"windowTitle,omitempty"`
	Path               []int    `json:"path"`
	Role               *string  `json:"role,omitempty"`
	Subrole            *string  `json:"subrole,omitempty"`
	Title              *string  `json:"title,omitempty"`
	Value              *string  `json:"value,omitempty"`
	ElementDescription *string  `json:"elementDescription,omitempty"`
	Identifier         *string  `json:"identifier,omitempty"`
	Frame              *Rect    `json:"frame,omitempty"`
	Enabled            *bool    `json:"enabled,omitempty"`
	Actions            []string `json:"actions"`
}

type UIElementQueryResult struct {
	PID                 int32           `json:"pid"`
	AppName             *string         `json:"appName,omitempty"`
	SearchedWindowCount int             `json:"searchedWindowCount"`
	ScannedElementCount int             `json:"scannedElementCount"`
	Matches             []UIElementInfo `json:"matches"`
}

type UIElementPressResult struct {
	PID         int32   `json:"pid"`
	AppName     *string `json:"appName,omitempty"`
	WindowIndex int     `json:"windowIndex"`
	Path        []int   `json:"path"`
	Role        *string `json:"role,omitempty"`
	Title       *string `json:"title,omitempty"`
	Action      string  `json:"action"`
}

type UIElementSetValueResult struct {
	PID            int32   `json:"pid"`
	AppName        *string `json:"appName,omitempty"`
	WindowIndex    int     `json:"windowIndex"`
	Path           []int   `json:"path"`
	Role           *string `json:"role,omitempty"`
	Title          *string `json:"title,omitempty"`
	ValueType      string  `json:"valueType"`
	RequestedValue string  `json:"requestedValue"`
	PreviousValue  *string `json:"previousValue,omitempty"`
	ResultingValue *string `json:"resultingValue,omitempty"`
}

// Value is the input of set_value: a string, number or boolean.
type Value struct {
	Kind   string // "string", "number" or "bool"
	String string
	Number float64
	Bool   bool
}

func (v Value) Text() string {
	switch v.Kind {
	case "number":
		return strconv.FormatFloat(v.Number, 'f', -1, 64)
	case "bool":
		return strconv.FormatBool(v.Bool)
	default:
		return v.String
	}
}

type MouseButton string

const (
	ButtonLeft   MouseButton = "left"
	ButtonRight  MouseButton = "right"
	ButtonMiddle MouseButton = "middle"
)

type ScrollDirection string

const (
	ScrollUp    ScrollDirection = "up"
	ScrollDown  ScrollDirection = "down"
	ScrollLeft  ScrollDirection = "left"
	ScrollRight ScrollDirection = "right"
)

type Delivery string

const (
	DeliveryBackground Delivery = "background"
	DeliveryDirect     Delivery = "direct"
)

type TextStrategy string

const (
	TextAuto         TextStrategy = "auto"
	TextUnicodeEvent TextStrategy = "unicodeEvent"
	TextPasteboard   TextStrategy = "pasteboard"
)

type ScrollResult struct {
	DeltaX      int32
	DeltaY      int32
	Strategy    string // accessibilityAction or eventInjection
	TargetPoint *Point
}

type TypeResult struct {
	CharactersSent   int
	Strategy         TextStrategy
	ClipboardRestore bool
}

func Ptr[T any](v T) *T { return &v }

// StrPtr returns nil for empty strings, matching Swift's trimmed-optional behaviour.
func StrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
