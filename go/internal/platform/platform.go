// Package platform defines what an operating system backend must provide.
// The MCP tools in package tools are written once against this interface.
package platform

import "github.com/yosoyjaff/computer-use/go/internal/core"

// Node is an opaque accessibility element handle owned by the backend
// (an AT-SPI object reference on Linux, a UI Automation element on Windows).
type Node any

// NodeInfo describes one accessibility element.
type NodeInfo struct {
	// Role is already mapped to the friendly role vocabulary used in snapshots
	// ("button", "text field", "window", ...). Subrole is optional.
	Role, Subrole string
	Title         string
	Value         string
	Description   string
	Identifier    string
	Enabled       *bool
	Settable      bool
	// Actions are the platform action names. When the element has a primary
	// activation action it must come first.
	Actions []string
	Frame   *core.Rect
	// Hidden marks off-screen subtrees (background browser tabs, closed popup
	// menus). Snapshots skip them, like macOS only exposes the visible tab.
	Hidden bool
}

// Backend is implemented once per operating system.
type Backend interface {
	core.DesktopProbe

	// Name identifies the backend, e.g. "linux-wayland", "linux-x11", "windows".
	Name() string
	OSVersion() string
	Permissions(prompt bool) core.PermissionStatus

	ListApps(includeBackground bool) ([]core.AppInfo, error)
	// App looks up a running app by PID.
	App(pid int32) (core.AppInfo, bool)
	Activate(pid int32) error

	// Accessibility tree.
	AppWindows(pid int32) ([]Node, error)
	// MenuBar returns app-level menu items that are not part of a window tree.
	MenuBar(pid int32) []Node
	Children(n Node) []Node
	Describe(n Node) NodeInfo
	Focused(pid int32) (Node, bool)
	SameNode(a, b Node) bool
	// DoAction runs action (empty means the primary action) and returns the action name used.
	DoAction(n Node, action string) (string, error)
	SetValue(n Node, v core.Value) error
	// Release frees handles that are no longer referenced by any snapshot.
	Release(nodes []Node)

	// Windows and capture.
	ListWindows(pid *int32) ([]core.WindowInfo, error)
	CaptureWindow(pid int32, windowID *uint32, scale float64) (*core.Capture, error)

	// Input. Background delivery must not move the user's pointer or steal focus
	// when the platform allows it; direct delivery may (the caller activates the app first).
	Click(pid int32, p core.Point, button core.MouseButton, count int) error
	Scroll(pid int32, dir core.ScrollDirection, amount int, at *core.Point) (core.ScrollResult, error)
	Drag(pid int32, from, to core.Point) error
	PressKey(pid int32, key core.KeySpec, delivery core.Delivery) error
	TypeText(pid int32, text string, strategy core.TextStrategy, delivery core.Delivery) (core.TypeResult, error)

	// Overlay returns the live desktop cursor, or nil when the platform cannot draw one.
	Overlay() core.OverlayRuntime

	// Notes are platform limitations appended to app guidance.
	Notes() []string
	// FrameReliability caps the frame reliability reported to agents: high, medium or low.
	FrameReliability() string
}
