//go:build windows

package windows

import (
	"math"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

var (
	clsidCUIAutomation = mustGUID("{FF48DBA4-60EF-4201-AA87-54103EEF594E}")
	iidIUIAutomation   = mustGUID("{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}")

	iidInvokePattern         = mustGUID("{FB377FBE-8EA6-46D5-9C73-6499642D3059}")
	iidValuePattern          = mustGUID("{A94CD8B1-0844-4CD6-9D2D-640537AB39E9}")
	iidRangeValuePattern     = mustGUID("{59213F4F-7346-49E5-B120-80555987A148}")
	iidTogglePattern         = mustGUID("{94CF8058-9B8D-4AB9-8BFD-4CD0A33C8C70}")
	iidExpandCollapsePattern = mustGUID("{619BE086-1F4E-4EE4-BAFA-210128738730}")
	iidSelectionItemPattern  = mustGUID("{A8EFA66A-0FDA-421A-9194-38021F3578EA}")
	iidScrollItemPattern     = mustGUID("{B488300F-D015-4F19-9C29-BB595E3645EF}")
	iidLegacyPattern         = mustGUID("{828055AD-355B-4435-86D5-3B51C14A9B1B}")
)

// IUIAutomation vtable slots.
const (
	uiaCompareElements      = 3
	uiaElementFromHandle    = 6
	uiaGetFocusedElement    = 8
	uiaGetControlViewWalker = 14
)

// IUIAutomationTreeWalker slots.
const (
	walkerFirstChild  = 4
	walkerNextSibling = 6
)

// IUIAutomationElement slots.
const (
	elSetFocus                = 3
	elGetCurrentPropertyValue = 10
	elGetCurrentPatternAs     = 14
	elCurrentProcessID        = 20
	elCurrentControlType      = 21
	elCurrentName             = 23
	elCurrentHasKeyboardFocus = 26
	elCurrentIsFocusable      = 27
	elCurrentIsEnabled        = 28
	elCurrentAutomationID     = 29
	elCurrentClassName        = 30
	elCurrentHelpText         = 31
	elCurrentNativeWindow     = 36
	elCurrentIsOffscreen      = 38
	elCurrentBoundingRect     = 43
)

// UI Automation property and pattern IDs.
const (
	propIsExpandCollapseAvailable = 30028
	propIsInvokeAvailable         = 30031
	propIsRangeValueAvailable     = 30033
	propIsScrollItemAvailable     = 30035
	propIsSelectionItemAvailable  = 30036
	propIsTogglePatternAvailable  = 30041
	propIsValuePatternAvailable   = 30043
	propValueValue                = 30045
	propValueIsReadOnly           = 30046
	propRangeValueValue           = 30047
	propRangeValueIsReadOnly      = 30048
	propRangeValueSmallChange     = 30053
	propExpandCollapseState       = 30070
	propToggleState               = 30086
	propIsLegacyAvailable         = 30090
	propLegacyDefaultAction       = 30100

	patInvoke         = 10000
	patValue          = 10002
	patRangeValue     = 10003
	patExpandCollapse = 10005
	patSelectionItem  = 10010
	patToggle         = 10015
	patScrollItem     = 10017
	patLegacy         = 10018
)

// element is a UI Automation element handle; it is a platform.Node.
type element struct{ obj *comObject }

type uia struct {
	w      *worker
	auto   *comObject
	walker *comObject
}

func newUIA(w *worker) (*uia, error) {
	u := &uia{w: w}
	var err error
	w.do(func() {
		var auto *comObject
		r, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, 0x1|0x4, // CLSCTX_INPROC_SERVER|LOCAL_SERVER
			uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&auto)))
		if err = hresult(r, "CoCreateInstance(CUIAutomation)"); err != nil {
			return
		}
		u.auto = auto
		var walker *comObject
		if err = hresult(auto.call(uiaGetControlViewWalker, uintptr(unsafe.Pointer(&walker))), "ControlViewWalker"); err != nil {
			return
		}
		u.walker = walker
	})
	return u, err
}

func (u *uia) fromHandle(h hwnd) (*element, bool) {
	var e *element
	u.w.do(func() {
		var obj *comObject
		if hresult(u.auto.call(uiaElementFromHandle, uintptr(h), uintptr(unsafe.Pointer(&obj))), "ElementFromHandle") == nil && obj != nil {
			e = &element{obj}
		}
	})
	return e, e != nil
}

func (u *uia) focused() (*element, bool) {
	var e *element
	u.w.do(func() {
		var obj *comObject
		if hresult(u.auto.call(uiaGetFocusedElement, uintptr(unsafe.Pointer(&obj))), "GetFocusedElement") == nil && obj != nil {
			e = &element{obj}
		}
	})
	return e, e != nil
}

func (u *uia) children(e *element) []*element {
	var out []*element
	u.w.do(func() {
		var child *comObject
		if hresult(u.walker.call(walkerFirstChild, uintptr(unsafe.Pointer(e.obj)), uintptr(unsafe.Pointer(&child))), "FirstChild") != nil {
			return
		}
		for child != nil && len(out) < 2000 {
			out = append(out, &element{child})
			var next *comObject
			if hresult(u.walker.call(walkerNextSibling, uintptr(unsafe.Pointer(child)), uintptr(unsafe.Pointer(&next))), "NextSibling") != nil {
				break
			}
			child = next
		}
	})
	return out
}

func (u *uia) same(a, b *element) bool {
	var same int32
	u.w.do(func() {
		u.auto.call(uiaCompareElements, uintptr(unsafe.Pointer(a.obj)), uintptr(unsafe.Pointer(b.obj)), uintptr(unsafe.Pointer(&same)))
	})
	return same != 0
}

func (u *uia) release(es []*element) {
	u.w.do(func() {
		for _, e := range es {
			if e != nil {
				e.obj.release()
			}
		}
	})
}

// The helpers below run on the worker thread.

func (e *element) bstr(slot int) string {
	var b *uint16
	if int32(e.obj.call(slot, uintptr(unsafe.Pointer(&b)))) < 0 {
		return ""
	}
	defer freeBSTR(b)
	return bstrString(b)
}

func (e *element) i32(slot int) int32 {
	var v int32
	e.obj.call(slot, uintptr(unsafe.Pointer(&v)))
	return v
}

func (e *element) prop(id int) variant {
	var v variant
	e.obj.call(elGetCurrentPropertyValue, uintptr(id), uintptr(unsafe.Pointer(&v)))
	return v
}

func (e *element) propBool(id int) bool {
	v := e.prop(id)
	defer v.clear()
	return v.boolean()
}

func (e *element) propString(id int) string {
	v := e.prop(id)
	defer v.clear()
	return v.str()
}

func (e *element) propInt(id int) (int32, bool) {
	v := e.prop(id)
	defer v.clear()
	return v.int()
}

func (e *element) propFloat(id int) (float64, bool) {
	v := e.prop(id)
	defer v.clear()
	return v.float()
}

func (e *element) pattern(id int, iid *windows.GUID) *comObject {
	var p *comObject
	if int32(e.obj.call(elGetCurrentPatternAs, uintptr(id), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p)))) < 0 {
		return nil
	}
	return p
}

func (e *element) pid() int32 { return e.i32(elCurrentProcessID) }

func (e *element) frame() *core.Rect {
	var r rect
	if int32(e.obj.call(elCurrentBoundingRect, uintptr(unsafe.Pointer(&r)))) < 0 || r.Right <= r.Left || r.Bottom <= r.Top {
		return nil
	}
	return &core.Rect{X: float64(r.Left), Y: float64(r.Top), Width: float64(r.Right - r.Left), Height: float64(r.Bottom - r.Top)}
}

func (e *element) nativeWindow() hwnd {
	var h uintptr
	e.obj.call(elCurrentNativeWindow, uintptr(unsafe.Pointer(&h)))
	return hwnd(h)
}

// describe maps a UI Automation element to the shared snapshot vocabulary.
func (u *uia) describe(e *element) platform.NodeInfo {
	var info platform.NodeInfo
	u.w.do(func() {
		ct := e.i32(elCurrentControlType)
		info.Title = e.bstr(elCurrentName)
		info.Description = e.bstr(elCurrentHelpText)
		info.Identifier = e.bstr(elCurrentAutomationID)
		enabled := e.i32(elCurrentIsEnabled) != 0
		info.Enabled = &enabled
		info.Frame = e.frame()
		info.Hidden = e.i32(elCurrentIsOffscreen) != 0

		hasValue := e.propBool(propIsValuePatternAvailable)
		valueWritable := hasValue && !e.propBool(propValueIsReadOnly)
		hasRange := e.propBool(propIsRangeValueAvailable)
		if hasValue {
			info.Value = e.propString(propValueValue)
		} else if hasRange {
			if f, ok := e.propFloat(propRangeValueValue); ok {
				info.Value = formatNumber(f)
			}
		}
		hasToggle := e.propBool(propIsTogglePatternAvailable)
		if hasToggle && info.Value == "" {
			if s, ok := e.propInt(propToggleState); ok {
				info.Value = formatNumber(float64(s))
			}
		}
		info.Settable = valueWritable || (hasRange && !e.propBool(propRangeValueIsReadOnly))
		info.Role, info.Subrole = roleFor(ct, valueWritable, e.bstr(elCurrentClassName))

		var actions []string
		if e.propBool(propIsInvokeAvailable) {
			actions = append(actions, "Invoke")
		}
		if hasToggle {
			actions = append(actions, "Toggle")
		}
		if e.propBool(propIsSelectionItemAvailable) {
			actions = append(actions, "Select")
		}
		if e.propBool(propIsExpandCollapseAvailable) {
			if s, _ := e.propInt(propExpandCollapseState); s == 1 {
				actions = append(actions, "Collapse")
			} else if s != 3 {
				actions = append(actions, "Expand")
			}
		}
		if hasRange && info.Settable {
			actions = append(actions, "Increment", "Decrement")
		}
		if e.propBool(propIsScrollItemAvailable) {
			actions = append(actions, "Scroll Into View")
		}
		if len(actions) == 0 && e.propBool(propIsLegacyAvailable) && e.propString(propLegacyDefaultAction) != "" {
			actions = append(actions, "DoDefaultAction")
		}
		if e.i32(elCurrentIsFocusable) != 0 {
			actions = append(actions, "Focus")
		}
		for i, a := range actions {
			if core.IsPrimaryAction(a) {
				actions[0], actions[i] = actions[i], actions[0]
				break
			}
		}
		info.Actions = actions
	})
	return info
}

func formatNumber(f float64) string { return core.Value{Kind: "number", Number: f}.Text() }

func roleFor(ct int32, writableValue bool, class string) (string, string) {
	switch ct {
	case 50000:
		return "button", ""
	case 50001:
		return "calendar", ""
	case 50002:
		return "checkbox", ""
	case 50003:
		return "combo box", ""
	case 50004:
		if strings.Contains(strings.ToLower(class), "password") {
			return "text field", "secure text field"
		}
		return "text field", ""
	case 50005:
		return "link", ""
	case 50006:
		return "image", ""
	case 50007, 50024, 50029:
		return "row", ""
	case 50008:
		return "list", ""
	case 50009:
		return "menu", ""
	case 50010:
		return "menu bar", ""
	case 50011:
		return "menu item", ""
	case 50012:
		return "progress bar", ""
	case 50013:
		return "radio button", ""
	case 50014:
		return "scrollbar", ""
	case 50015:
		return "slider", ""
	case 50016:
		return "incrementor", ""
	case 50017:
		return "status bar", ""
	case 50018:
		return "tab group", ""
	case 50019:
		return "tab", ""
	case 50020:
		return "text", ""
	case 50021, 50040:
		return "toolbar", ""
	case 50022:
		return "tooltip", ""
	case 50023:
		return "outline", ""
	case 50026:
		return "group", ""
	case 50028, 50036:
		return "table", ""
	case 50030:
		if writableValue || strings.Contains(strings.ToLower(class), "richedit") {
			return "text area", ""
		}
		return "web area", ""
	case 50031:
		return "button", "split button"
	case 50032:
		return "window", "standard window"
	case 50034:
		return "header", ""
	case 50035:
		return "column", ""
	case 50037:
		return "title bar", ""
	case 50038:
		return "separator", ""
	}
	return "container", "" // custom, pane, thumb, semantic zoom
}

// doAction runs a UI Automation pattern matched by name; empty means primary.
func (u *uia) doAction(e *element, action string) (string, error) {
	want := core.NormalizeActionName(action)
	var name string
	var err error
	u.w.do(func() {
		run := func(pat int, iid *windows.GUID, slot int, label string, args ...uintptr) bool {
			p := e.pattern(pat, iid)
			if p == nil {
				return false
			}
			defer p.release()
			if r := p.call(slot, args...); int32(r) < 0 {
				err = hresult(r, label)
				return true
			}
			name = label
			return true
		}
		focus := func() bool {
			if e.i32(elCurrentIsFocusable) == 0 {
				return false
			}
			if r := e.obj.call(elSetFocus); int32(r) < 0 {
				err = hresult(r, "SetFocus")
			} else {
				name = "Focus"
			}
			return true
		}
		expandCollapse := func() bool {
			slot := 3 // Expand
			if s, _ := e.propInt(propExpandCollapseState); s == 1 {
				slot = 4 // Collapse
			}
			return run(patExpandCollapse, &iidExpandCollapsePattern, slot, map[int]string{3: "Expand", 4: "Collapse"}[slot])
		}
		step := func(up bool) bool {
			cur, ok := e.propFloat(propRangeValueValue)
			if !ok {
				return false
			}
			small, _ := e.propFloat(propRangeValueSmallChange)
			if small == 0 {
				small = 1
			}
			if !up {
				small = -small
			}
			label := map[bool]string{true: "Increment", false: "Decrement"}[up]
			return run(patRangeValue, &iidRangeValuePattern, 3, label, uintptr(math.Float64bits(cur+small)))
		}
		switch want {
		case "", "press", "click", "activate", "invoke":
			_ = run(patInvoke, &iidInvokePattern, 3, "Invoke") ||
				run(patToggle, &iidTogglePattern, 3, "Toggle") ||
				run(patSelectionItem, &iidSelectionItemPattern, 3, "Select") ||
				expandCollapse() ||
				run(patLegacy, &iidLegacyPattern, 4, "DoDefaultAction") ||
				focus()
		case "toggle":
			run(patToggle, &iidTogglePattern, 3, "Toggle")
		case "select", "pick":
			run(patSelectionItem, &iidSelectionItemPattern, 3, "Select")
		case "expand", "collapse", "expandorcontract", "showmenu":
			expandCollapse()
		case "scrollintoview", "scrolltovisible":
			run(patScrollItem, &iidScrollItemPattern, 3, "Scroll Into View")
		case "focus", "raise":
			focus()
		case "increment", "decrement":
			step(want == "increment")
		case "dodefaultaction", "defaultaction":
			run(patLegacy, &iidLegacyPattern, 4, "DoDefaultAction")
		}
	})
	if err != nil {
		return "", core.Errf("UI Automation action failed: %v", err)
	}
	if name == "" {
		info := u.describe(e)
		if len(info.Actions) == 0 {
			return "", core.ErrInvalidArgument("Element has no available actions.")
		}
		return "", core.Errf("Action '%s' is not available. Available: %s.", action, strings.Join(info.Actions, ", "))
	}
	return name, nil
}

func (u *uia) setValue(e *element, v core.Value) error {
	var err error
	done := false
	u.w.do(func() {
		if v.Kind == "bool" {
			if p := e.pattern(patToggle, &iidTogglePattern); p != nil {
				defer p.release()
				done = true
				for i := 0; i < 3; i++ {
					s, _ := e.propInt(propToggleState)
					if (s == 1) == v.Bool {
						return
					}
					if r := p.call(3); int32(r) < 0 {
						err = hresult(r, "Toggle")
						return
					}
				}
				return
			}
		}
		if v.Kind == "number" {
			if p := e.pattern(patRangeValue, &iidRangeValuePattern); p != nil {
				defer p.release()
				done = true
				err = hresult(p.call(3, uintptr(math.Float64bits(v.Number))), "RangeValue.SetValue")
				return
			}
		}
		if p := e.pattern(patValue, &iidValuePattern); p != nil {
			defer p.release()
			done = true
			b, berr := newBSTR(v.Text())
			if berr != nil {
				err = berr
				return
			}
			defer freeBSTR(b)
			err = hresult(p.call(3, uintptr(unsafe.Pointer(b))), "Value.SetValue")
			return
		}
		if p := e.pattern(patLegacy, &iidLegacyPattern); p != nil {
			defer p.release()
			done = true
			s, _ := windows.UTF16PtrFromString(v.Text())
			err = hresult(p.call(5, uintptr(unsafe.Pointer(s))), "LegacyIAccessible.SetValue")
		}
	})
	if !done {
		return core.ErrInvalidArgument("Element value is not settable.")
	}
	if err != nil {
		return core.Errf("Failed to set the value: %v", err)
	}
	return nil
}
