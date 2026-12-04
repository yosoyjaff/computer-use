//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

const (
	ifAccessible   = "org.a11y.atspi.Accessible"
	ifComponent    = "org.a11y.atspi.Component"
	ifAction       = "org.a11y.atspi.Action"
	ifText         = "org.a11y.atspi.Text"
	ifEditableText = "org.a11y.atspi.EditableText"
	ifValue        = "org.a11y.atspi.Value"
	ifSelection    = "org.a11y.atspi.Selection"
	rootPath       = dbus.ObjectPath("/org/a11y/atspi/accessible/root")
	callTimeout    = 3 * time.Second
)

// AT-SPI state bits (AtspiStateType).
const (
	stateActive     = 1
	stateChecked    = 4
	stateEditable   = 7
	stateEnabled    = 8
	stateFocusable  = 11
	stateFocused    = 12
	stateMultiLine  = 17
	stateSensitive  = 24
	stateShowing    = 25
	stateVisible    = 30
	stateReadOnly   = 43
	coordTypeScreen = 0
)

// node is an AT-SPI object reference.
type node struct {
	bus  string
	path dbus.ObjectPath
}

type atspi struct {
	session *dbus.Conn
	mu      sync.Mutex
	conn    *dbus.Conn
	pids    map[string]int32 // bus name -> pid
}

func newATSPI(session *dbus.Conn) *atspi {
	return &atspi{session: session, pids: map[string]int32{}}
}

// bus connects to the accessibility bus on first use and makes sure toolkits
// expose their trees (org.a11y.Status.IsEnabled), like a screen reader does.
func (a *atspi) bus() (*dbus.Conn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn != nil && a.conn.Connected() {
		return a.conn, nil
	}
	if a.session == nil {
		return nil, errors.New("no D-Bus session bus")
	}
	obj := a.session.Object("org.a11y.Bus", "/org/a11y/bus")
	var addr string
	if err := obj.Call("org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
		return nil, fmt.Errorf("accessibility bus unavailable (is at-spi2-core installed?): %w", err)
	}
	conn, err := dbus.Dial(addr)
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		conn.Close()
		return nil, err
	}
	a.conn = conn
	return conn, nil
}

// enabled reports org.a11y.Status.IsEnabled; enable sets it to true.
func (a *atspi) enabled() bool {
	if a.session == nil {
		return false
	}
	v, err := a.session.Object("org.a11y.Bus", "/org/a11y/bus").GetProperty("org.a11y.Status.IsEnabled")
	if err != nil {
		return false
	}
	b, _ := v.Value().(bool)
	return b
}

// enable sets IsEnabled only. Never set org.a11y.Status.ScreenReaderEnabled:
// on GNOME that starts the Orca screen reader, which speaks out loud.
func (a *atspi) enable() error {
	if a.session == nil {
		return errors.New("no D-Bus session bus")
	}
	return a.session.Object("org.a11y.Bus", "/org/a11y/bus").SetProperty("org.a11y.Status.IsEnabled", dbus.MakeVariant(true))
}

func (a *atspi) call(n node, method string, out any, args ...any) error {
	conn, err := a.bus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	call := conn.Object(n.bus, n.path).CallWithContext(ctx, method, 0, args...)
	if call.Err != nil {
		return call.Err
	}
	if out == nil {
		return nil
	}
	return call.Store(out)
}

func (a *atspi) prop(n node, iface, name string) (dbus.Variant, error) {
	var v dbus.Variant
	err := a.call(n, "org.freedesktop.DBus.Properties.Get", &v, iface, name)
	return v, err
}

type objRef struct {
	Bus  string
	Path dbus.ObjectPath
}

func (a *atspi) children(n node) []node {
	var refs []objRef
	if err := a.call(n, ifAccessible+".GetChildren", &refs); err != nil {
		return nil
	}
	out := make([]node, 0, len(refs))
	for _, r := range refs {
		if r.Path == "/org/a11y/atspi/null" || r.Bus == "" {
			continue
		}
		out = append(out, node{bus: r.Bus, path: r.Path})
	}
	return out
}

// appBuses lists the registered applications as (bus, pid).
func (a *atspi) appBuses() map[string]int32 {
	conn, err := a.bus()
	if err != nil {
		return nil
	}
	apps := a.children(node{bus: "org.a11y.atspi.Registry", path: rootPath})
	out := map[string]int32{}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, app := range apps {
		pid, ok := a.pids[app.bus]
		if !ok {
			var p uint32
			if err := conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, app.bus).Store(&p); err != nil {
				continue
			}
			pid = int32(p)
			a.pids[app.bus] = pid
		}
		out[app.bus] = pid
	}
	return out
}

func (a *atspi) appRoot(pid int32) (node, bool) {
	for bus, p := range a.appBuses() {
		if p == pid {
			return node{bus: bus, path: rootPath}, true
		}
	}
	return node{}, false
}

type states []uint32

func (s states) has(bit uint) bool {
	idx := bit / 32
	if int(idx) >= len(s) {
		return false
	}
	return s[idx]&(1<<(bit%32)) != 0
}

func (a *atspi) state(n node) states {
	var s []uint32
	_ = a.call(n, ifAccessible+".GetState", &s)
	return s
}

func (a *atspi) interfaces(n node) map[string]bool {
	var list []string
	_ = a.call(n, ifAccessible+".GetInterfaces", &list)
	m := make(map[string]bool, len(list))
	for _, i := range list {
		m[i] = true
	}
	return m
}

// windows returns the top-level windows of an app, the active one first.
func (a *atspi) windows(pid int32) ([]node, error) {
	root, ok := a.appRoot(pid)
	if !ok {
		// Not registered with AT-SPI: the caller falls back to screenshot + coordinates.
		return nil, nil
	}
	all := a.children(root)
	var active, showing, rest []node
	for _, w := range all {
		st := a.state(w)
		switch {
		case st.has(stateActive):
			active = append(active, w)
		case st.has(stateShowing) || st.has(stateVisible):
			showing = append(showing, w)
		default:
			rest = append(rest, w)
		}
	}
	return append(append(active, showing...), rest...), nil
}

type accessibleProps struct {
	name, description, id string
	childCount            int32
}

func (a *atspi) accessibleProps(n node) accessibleProps {
	var m map[string]dbus.Variant
	var p accessibleProps
	if err := a.call(n, "org.freedesktop.DBus.Properties.GetAll", &m, ifAccessible); err != nil {
		return p
	}
	p.name, _ = m["Name"].Value().(string)
	p.description, _ = m["Description"].Value().(string)
	p.id, _ = m["AccessibleId"].Value().(string)
	p.childCount, _ = m["ChildCount"].Value().(int32)
	return p
}

type actionInfo struct {
	Name, Description, KeyBinding string
}

// actionNames returns the non-localized action names (GetActions returns
// localized ones on GTK4, e.g. "Pulsar" instead of "click").
func (a *atspi) actionNames(n node) []string {
	var count int32
	if v, err := a.prop(n, ifAction, "NActions"); err == nil {
		count, _ = v.Value().(int32)
	}
	names := make([]string, 0, count)
	for i := int32(0); i < count && i < 64; i++ {
		var name string
		if err := a.call(n, ifAction+".GetName", &name, i); err != nil || name == "" {
			names = append(names, "")
			continue
		}
		names = append(names, name)
	}
	return names
}

func (a *atspi) actions(n node) []string {
	all := a.actionNames(n)
	names := make([]string, 0, len(all))
	for _, name := range all {
		if name != "" {
			names = append(names, name)
		}
	}
	// Primary activation action first.
	for i, name := range names {
		if core.IsPrimaryAction(name) {
			names[0], names[i] = names[i], names[0]
			break
		}
	}
	return names
}

func (a *atspi) extents(n node) *core.Rect {
	var r struct{ X, Y, W, H int32 }
	if err := a.call(n, ifComponent+".GetExtents", &r, uint32(coordTypeScreen)); err != nil {
		return nil
	}
	if r.W <= 0 || r.H <= 0 {
		return nil
	}
	return &core.Rect{X: float64(r.X), Y: float64(r.Y), Width: float64(r.W), Height: float64(r.H)}
}

func (a *atspi) text(n node, limit int32) string {
	var count int32
	if v, err := a.prop(n, ifText, "CharacterCount"); err == nil {
		count, _ = v.Value().(int32)
	}
	if count <= 0 {
		return ""
	}
	if count > limit {
		count = limit
	}
	var s string
	_ = a.call(n, ifText+".GetText", &s, int32(0), count)
	return strings.TrimSpace(s)
}

func (a *atspi) numericValue(n node) (float64, bool) {
	v, err := a.prop(n, ifValue, "CurrentValue")
	if err != nil {
		return 0, false
	}
	f, ok := v.Value().(float64)
	return f, ok
}

func (a *atspi) describe(n node) platform.NodeInfo {
	props := a.accessibleProps(n)
	var roleName string
	_ = a.call(n, ifAccessible+".GetRoleName", &roleName)
	st := a.state(n)
	ifaces := a.interfaces(n)

	info := platform.NodeInfo{
		Title:       strings.TrimSpace(props.name),
		Description: strings.TrimSpace(props.description),
		Identifier:  props.id,
	}
	if props.description == props.name {
		info.Description = ""
	}
	// Background browser tabs report visible but not showing.
	info.Hidden = !st.has(stateShowing)
	enabled := st.has(stateEnabled) || st.has(stateSensitive)
	info.Enabled = &enabled
	info.Role, info.Subrole = friendlyRole(roleName, st)

	if ifaces[ifComponent] {
		info.Frame = a.extents(n)
	}
	if ifaces[ifAction] {
		info.Actions = a.actions(n)
	}
	switch {
	case ifaces[ifText] && isTextLike(info.Role):
		info.Value = a.text(n, 2000)
	case ifaces[ifValue]:
		if f, ok := a.numericValue(n); ok {
			info.Value = trimFloat(f)
		}
	}
	if info.Role == "checkbox" || info.Role == "radio button" || info.Role == "toggle button" {
		if st.has(stateChecked) {
			info.Value = "1"
		} else {
			info.Value = "0"
		}
	}
	info.Settable = (ifaces[ifEditableText] && st.has(stateEditable) && !st.has(stateReadOnly)) ||
		(ifaces[ifValue] && !st.has(stateReadOnly) && info.Role != "progress bar")
	return info
}

func isTextLike(role string) bool {
	switch role {
	case "text field", "text area", "secure text field", "search text field", "combo box", "terminal", "text", "heading", "link", "cell", "paragraph":
		return true
	}
	return false
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%.4f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// friendlyRole maps AT-SPI role names to the snapshot vocabulary shared with macOS.
func friendlyRole(role string, st states) (string, string) {
	switch role {
	case "frame", "window":
		return "window", "standard window"
	case "dialog", "alert", "file chooser", "color chooser", "font chooser":
		return "window", "dialog"
	case "push button", "button", "push button menu":
		return "button", ""
	case "toggle button":
		return "toggle button", ""
	case "label", "static", "caption", "accelerator label":
		return "text", ""
	case "entry":
		return "text field", ""
	case "password text":
		return "text field", "secure text field"
	case "text", "editbar":
		if st.has(stateMultiLine) {
			return "text area", ""
		}
		if st.has(stateEditable) {
			return "text field", ""
		}
		return "text", ""
	case "terminal":
		return "text area", "terminal"
	case "check box", "check menu item":
		if role == "check menu item" {
			return "menu item", ""
		}
		return "checkbox", ""
	case "radio button":
		return "radio button", ""
	case "radio menu item", "menu item", "tearoff menu item", "menu item checkbox", "menu item radio":
		return "menu item", ""
	case "slider":
		return "slider", ""
	case "spin button":
		return "incrementor", ""
	case "scroll pane", "viewport":
		return "scroll area", ""
	case "scroll bar":
		return "scrollbar", ""
	case "table", "tree table":
		return "table", ""
	case "table row":
		return "row", ""
	case "table cell":
		return "cell", ""
	case "column header", "table column header":
		return "column", ""
	case "row header", "table row header":
		return "row", ""
	case "link":
		return "link", ""
	case "image", "icon", "desktop icon":
		return "image", ""
	case "text box", "search box":
		if st.has(stateMultiLine) {
			return "text area", ""
		}
		if role == "search box" {
			return "text field", "search text field"
		}
		return "text field", ""
	case "generic", "group", "tab panel", "panel", "filler", "section", "grouping", "form", "layered pane", "root pane", "glass pane",
		"internal frame", "option pane", "redundant object", "unknown", "block quote", "landmark", "article":
		return "container", ""
	case "tool bar":
		return "toolbar", ""
	case "menu bar":
		return "menu bar", ""
	case "menu", "popup menu":
		return "menu", ""
	case "combo box":
		return "combo box", ""
	case "list", "list box":
		return "list", ""
	case "list item", "option":
		return "row", ""
	case "tree":
		return "outline", ""
	case "tree item":
		return "row", ""
	case "page tab list", "tab list":
		return "tab group", ""
	case "page tab", "tab":
		return "tab", ""
	case "split pane":
		return "split group", ""
	case "document web", "document frame", "document text", "html container":
		return "web area", ""
	case "status bar":
		return "status bar", ""
	case "progress bar", "level bar":
		return "progress bar", ""
	case "separator":
		return "separator", ""
	case "heading":
		return "heading", ""
	case "paragraph":
		return "text", ""
	case "tool tip":
		return "tooltip", ""
	case "application":
		return "application", ""
	case "":
		return "", ""
	}
	return role, ""
}

var actionAliases = map[string][]string{
	"showmenu":         {"showmenu", "menu", "popup", "contextmenu", "showcontextmenu"},
	"press":            {"press", "click", "activate", "jump", "toggle"},
	"pick":             {"pick", "select", "activate"},
	"confirm":          {"confirm", "activate", "press", "click"},
	"cancel":           {"cancel", "close", "dismiss"},
	"raise":            {"raise", "activate"},
	"expandorcontract": {"expandorcontract", "expand", "collapse", "toggle"},
}

// doAction runs an AT-SPI action matched by name; an empty name runs the primary action.
func (a *atspi) doAction(n node, action string) (string, error) {
	names := a.actionNames(n)
	list := make([]actionInfo, len(names))
	for i, nm := range names {
		list[i].Name = nm
	}
	want := core.NormalizeActionName(action)

	pick := -1
	if want == "" || want == "press" {
		for i, ac := range list {
			if core.IsPrimaryAction(ac.Name) {
				pick = i
				break
			}
		}
		if pick < 0 && len(list) > 0 && want == "" {
			pick = 0
		}
	}
	if pick < 0 && want != "" {
		candidates := append([]string{want}, actionAliases[want]...)
		for _, c := range candidates {
			for i, ac := range list {
				if core.NormalizeActionName(ac.Name) == c {
					pick = i
					break
				}
			}
			if pick >= 0 {
				break
			}
		}
	}
	if pick < 0 {
		// Actions AT-SPI expresses through other interfaces.
		switch want {
		case "increment", "decrement":
			return a.step(n, want == "increment")
		case "scrolltovisible":
			if err := a.call(n, ifComponent+".ScrollTo", nil, uint32(4)); err == nil { // ANYWHERE
				return "scroll to visible", nil
			}
		case "raise", "focus":
			var ok bool
			if err := a.call(n, ifComponent+".GrabFocus", &ok); err == nil && ok {
				return "grab focus", nil
			}
		case "pick", "select":
			if a.selectInParent(n) {
				return "select", nil
			}
		case "":
			// Clicking a text field or combo box without actions means focusing it.
			if a.state(n).has(stateFocusable) {
				var ok bool
				if err := a.call(n, ifComponent+".GrabFocus", &ok); err == nil && ok {
					return "grab focus", nil
				}
			}
		}
		if len(list) == 0 {
			return "", core.ErrInvalidArgument("Element has no available actions.")
		}
		names := make([]string, len(list))
		for i, ac := range list {
			names[i] = core.FriendlyActionName(ac.Name)
		}
		return "", core.Errf("Action '%s' is not available. Available: %s.", action, strings.Join(names, ", "))
	}
	var ok bool
	if err := a.call(n, ifAction+".DoAction", &ok, int32(pick)); err != nil {
		return "", core.Errf("AT-SPI action '%s' failed: %v", list[pick].Name, err)
	}
	if !ok {
		return "", core.Errf("AT-SPI action '%s' was rejected by the app.", list[pick].Name)
	}
	return list[pick].Name, nil
}

func (a *atspi) step(n node, up bool) (string, error) {
	cur, ok := a.numericValue(n)
	if !ok {
		return "", core.ErrInvalidArgument("Element has no numeric value to step.")
	}
	inc := 1.0
	if v, err := a.prop(n, ifValue, "MinimumIncrement"); err == nil {
		if f, ok := v.Value().(float64); ok && f > 0 {
			inc = f
		}
	}
	if !up {
		inc = -inc
	}
	conn, err := a.bus()
	if err != nil {
		return "", err
	}
	if err := conn.Object(n.bus, n.path).SetProperty(ifValue+".CurrentValue", dbus.MakeVariant(cur+inc)); err != nil {
		return "", err
	}
	if up {
		return "increment", nil
	}
	return "decrement", nil
}

func (a *atspi) selectInParent(n node) bool {
	v, err := a.prop(n, ifAccessible, "Parent")
	if err != nil {
		return false
	}
	ref, ok := v.Value().([]any)
	if !ok || len(ref) != 2 {
		return false
	}
	bus, _ := ref[0].(string)
	path, _ := ref[1].(dbus.ObjectPath)
	parent := node{bus: bus, path: path}
	var idx int32
	if err := a.call(n, ifAccessible+".GetIndexInParent", &idx); err != nil {
		return false
	}
	var ok2 bool
	return a.call(parent, ifSelection+".SelectChild", &ok2, idx) == nil && ok2
}

func (a *atspi) setValue(n node, v core.Value) error {
	ifaces := a.interfaces(n)
	if ifaces[ifEditableText] {
		var ok bool
		if err := a.call(n, ifEditableText+".SetTextContents", &ok, v.Text()); err != nil {
			return core.Errf("Failed to set text: %v", err)
		}
		if !ok {
			return core.ErrInvalidArgument("The app rejected the new text value.")
		}
		return nil
	}
	if ifaces[ifValue] {
		var f float64
		switch v.Kind {
		case "number":
			f = v.Number
		case "bool":
			if v.Bool {
				f = 1
			}
		default:
			if _, err := fmt.Sscan(v.String, &f); err != nil {
				return core.Errf("Element expects a numeric value, got '%s'.", v.String)
			}
		}
		conn, err := a.bus()
		if err != nil {
			return err
		}
		return conn.Object(n.bus, n.path).SetProperty(ifValue+".CurrentValue", dbus.MakeVariant(f))
	}
	if v.Kind == "bool" {
		st := a.state(n)
		if st.has(stateChecked) != v.Bool {
			_, err := a.doAction(n, "")
			return err
		}
		return nil
	}
	return core.ErrInvalidArgument("Element value is not settable (no EditableText or Value interface).")
}

// focused finds the focused element of an app with a bounded search of its active window.
func (a *atspi) focused(pid int32) (node, bool) {
	windows, err := a.windows(pid)
	if err != nil || len(windows) == 0 {
		return node{}, false
	}
	budget := 3000
	var found node
	var ok bool
	var walk func(n node, depth int)
	walk = func(n node, depth int) {
		if ok || budget <= 0 || depth > 14 {
			return
		}
		budget--
		st := a.state(n)
		if st.has(stateFocused) {
			found, ok = n, true
			return
		}
		if !st.has(stateShowing) && depth > 0 {
			return
		}
		for _, c := range a.children(n) {
			walk(c, depth+1)
		}
	}
	walk(windows[0], 0)
	return found, ok
}

// insertText inserts at the caret of the focused editable element, without key events.
func (a *atspi) insertText(pid int32, text string) (bool, error) {
	n, ok := a.focused(pid)
	if !ok {
		return false, nil
	}
	ifaces := a.interfaces(n)
	if !ifaces[ifEditableText] {
		return false, nil
	}
	var caret int32
	if v, err := a.prop(n, ifText, "CaretOffset"); err == nil {
		caret, _ = v.Value().(int32)
	}
	if caret < 0 {
		caret = 0
	}
	countOf := func() int32 {
		var c int32
		if v, err := a.prop(n, ifText, "CharacterCount"); err == nil {
			c, _ = v.Value().(int32)
		}
		return c
	}
	before := countOf()
	var done bool
	length := int32(len([]rune(text)))
	if err := a.call(n, ifEditableText+".InsertText", &done, caret, text, length); err != nil {
		return false, err
	}
	// Some apps (Firefox's address bar) acknowledge InsertText without applying
	// it; only report success when the text really grew.
	if !done || countOf() < before+length {
		return false, nil
	}
	var moved bool
	_ = a.call(n, ifText+".SetCaretOffset", &moved, caret+length)
	return true, nil
}

// activeApp returns the pid whose window has the AT-SPI "active" state.
func (a *atspi) activeApp() (int32, bool) {
	for bus, pid := range a.appBuses() {
		for _, w := range a.children(node{bus: bus, path: rootPath}) {
			if a.state(w).has(stateActive) {
				return pid, true
			}
		}
	}
	return 0, false
}

// windowCounts returns how many top-level windows each registered pid has.
func (a *atspi) windowCounts() map[int32]int {
	out := map[int32]int{}
	for bus, pid := range a.appBuses() {
		var count int32
		if v, err := a.prop(node{bus: bus, path: rootPath}, ifAccessible, "ChildCount"); err == nil {
			count, _ = v.Value().(int32)
		}
		out[pid] += int(count)
	}
	return out
}
