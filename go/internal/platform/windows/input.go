//go:build windows

package windows

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

var namedVK = map[string]uint16{
	"Up": 0x26, "Down": 0x28, "Left": 0x25, "Right": 0x27,
	"Page_Up": 0x21, "Page_Down": 0x22, "Home": 0x24, "End": 0x23,
	"Return": 0x0D, "Tab": 0x09, "space": 0x20, "BackSpace": 0x08,
	"Delete": 0x2E, "Escape": 0x1B, "Insert": 0x2D, "Menu": 0x5D,
	"Print": 0x2C, "Caps_Lock": 0x14,
}

var modifierVK = map[string]uint16{"shift": 0x10, "ctrl": 0x11, "alt": 0x12, "super": 0x5B}

// extendedVK need KEYEVENTF_EXTENDEDKEY so they are not read as keypad keys.
var extendedVK = map[uint16]bool{0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true, 0x26: true,
	0x27: true, 0x28: true, 0x2D: true, 0x2E: true, 0x5B: true, 0x5D: true, 0x2C: true}

// keyVK maps a canonical key to a virtual-key code plus modifiers the
// character itself needs (e.g. shift for "A").
func keyVK(key string) (uint16, []string, bool) {
	if vk, ok := namedVK[key]; ok {
		return vk, nil, true
	}
	if strings.HasPrefix(key, "F") && len(key) > 1 {
		n := 0
		for _, c := range key[1:] {
			if c < '0' || c > '9' {
				n = -1
				break
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= 24 {
			return uint16(0x70 + n - 1), nil, true
		}
	}
	r := []rune(key)
	if len(r) != 1 || r[0] > 0xFFFF {
		return 0, nil, false
	}
	res, _, _ := procVkKeyScanW.Call(uintptr(r[0]))
	if int16(res) == -1 {
		return 0, nil, false
	}
	var mods []string
	shift := byte(res >> 8)
	if shift&1 != 0 {
		mods = append(mods, "shift")
	}
	if shift&2 != 0 {
		mods = append(mods, "ctrl")
	}
	if shift&4 != 0 {
		mods = append(mods, "alt")
	}
	return uint16(res & 0xFF), mods, true
}

type keybdInput struct {
	vk, scan    uint16
	flags, time uint32
	extra       uintptr
	_           [8]byte
}

type mouseInput struct {
	dx, dy                 int32
	mouseData, flags, time uint32
	extra                  uintptr
}

type input struct {
	typ uint32
	_   uint32
	u   [32]byte
}

const (
	inputMouse    = 0
	inputKeyboard = 1

	keyExtended = 0x1
	keyUp       = 0x2
	keyUnicode  = 0x4

	mouseLeftDown   = 0x2
	mouseLeftUp     = 0x4
	mouseRightDown  = 0x8
	mouseRightUp    = 0x10
	mouseMiddleDown = 0x20
	mouseMiddleUp   = 0x40
	mouseWheel      = 0x800
	mouseHWheel     = 0x1000
)

func vkInput(vk uint16, up bool) input {
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	k := keybdInput{vk: vk, scan: uint16(scan)}
	if extendedVK[vk] {
		k.flags |= keyExtended
	}
	if up {
		k.flags |= keyUp
	}
	in := input{typ: inputKeyboard}
	*(*keybdInput)(unsafe.Pointer(&in.u[0])) = k
	return in
}

func unicodeInput(unit uint16, up bool) input {
	k := keybdInput{scan: unit, flags: keyUnicode}
	if up {
		k.flags |= keyUp
	}
	in := input{typ: inputKeyboard}
	*(*keybdInput)(unsafe.Pointer(&in.u[0])) = k
	return in
}

func mouseEvent(flags uint32, data int32) input {
	in := input{typ: inputMouse}
	*(*mouseInput)(unsafe.Pointer(&in.u[0])) = mouseInput{flags: flags, mouseData: uint32(data)}
	return in
}

func sendInputs(ins ...input) error {
	if len(ins) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(ins[0]))
	if int(n) != len(ins) {
		return core.Errf("SendInput delivered %d of %d events (%v); a higher-integrity window may be in front.", n, len(ins), err)
	}
	return nil
}

func chordInputs(mods []string, vk uint16) []input {
	var ins []input
	for _, m := range mods {
		ins = append(ins, vkInput(modifierVK[m], false))
	}
	ins = append(ins, vkInput(vk, false), vkInput(vk, true))
	for i := len(mods) - 1; i >= 0; i-- {
		ins = append(ins, vkInput(modifierVK[mods[i]], true))
	}
	return ins
}

func buttonFlags(b core.MouseButton) (down, up uint32, msgDown, msgUp, msgDbl uint32, mk uintptr) {
	switch b {
	case core.ButtonRight:
		return mouseRightDown, mouseRightUp, 0x0204, 0x0205, 0x0206, 0x2
	case core.ButtonMiddle:
		return mouseMiddleDown, mouseMiddleUp, 0x0207, 0x0208, 0x0209, 0x10
	}
	return mouseLeftDown, mouseLeftUp, 0x0201, 0x0202, 0x0203, 0x1
}

func setCursor(p core.Point) error {
	if r, _, err := procSetCursorPos.Call(uintptr(int32(p.X)), uintptr(int32(p.Y))); r == 0 {
		return core.Errf("SetCursorPos failed: %v", err)
	}
	return nil
}

func cursorPos() (core.Point, bool) {
	var pt point
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return core.Point{}, false
	}
	return core.Point{X: float64(pt.X), Y: float64(pt.Y)}, true
}

// ---- Window messages (background delivery) ----

func post(h hwnd, msg uint32, wparam, lparam uintptr) error {
	if r, _, err := procPostMessageW.Call(uintptr(h), uintptr(msg), wparam, lparam); r == 0 {
		return core.Errf("PostMessage failed: %v", err)
	}
	return nil
}

func makeLParam(x, y int32) uintptr { return uintptr(uint16(x)) | uintptr(uint16(y))<<16 }

// childAt finds the deepest child of top under a screen point and returns it
// with the point in its client coordinates.
func childAt(top hwnd, p core.Point) (hwnd, int32, int32) {
	h := top
	for i := 0; i < 32; i++ {
		pt := point{int32(p.X), int32(p.Y)}
		procScreenToClient.Call(uintptr(h), uintptr(unsafe.Pointer(&pt)))
		c, _, _ := procChildWindowFromPointEx.Call(uintptr(h), packPoint(pt.X, pt.Y), cwpSkipInvisible|cwpSkipDisabled|cwpSkipTransp)
		if c == 0 || hwnd(c) == h {
			return h, pt.X, pt.Y
		}
		h = hwnd(c)
	}
	pt := point{int32(p.X), int32(p.Y)}
	procScreenToClient.Call(uintptr(h), uintptr(unsafe.Pointer(&pt)))
	return h, pt.X, pt.Y
}

type guiThreadInfo struct {
	size, flags                                        uint32
	active, focus, capture, menuOwner, moveSize, caret uintptr
	caretRect                                          rect
}

// focusWindow is the control with keyboard focus in the thread owning h.
func focusWindow(h hwnd) hwnd {
	_, tid := windowPID(h)
	gti := guiThreadInfo{}
	gti.size = uint32(unsafe.Sizeof(gti))
	if r, _, _ := procGetGUIThreadInfo.Call(uintptr(tid), uintptr(unsafe.Pointer(&gti))); r != 0 && gti.focus != 0 {
		return hwnd(gti.focus)
	}
	return h
}

func keyLParam(vk uint16, up bool) uintptr {
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	l := uintptr(1) | (scan&0xFF)<<16
	if extendedVK[vk] {
		l |= 1 << 24
	}
	if up {
		l |= 1<<30 | 1<<31
	}
	return l
}

func postKey(target hwnd, vk uint16) error {
	if err := post(target, 0x0100, uintptr(vk), keyLParam(vk, false)); err != nil { // WM_KEYDOWN
		return err
	}
	return post(target, 0x0101, uintptr(vk), keyLParam(vk, true)) // WM_KEYUP
}

func postText(target hwnd, text string) error {
	for _, unit := range utf16.Encode([]rune(strings.ReplaceAll(text, "\r\n", "\n"))) {
		if unit == '\n' {
			unit = '\r'
		}
		if err := post(target, 0x0102, uintptr(unit), 1); err != nil { // WM_CHAR
			return err
		}
	}
	return nil
}

// ---- Clipboard ----

func withClipboard(f func() error) error {
	for i := 0; i < 10; i++ {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			defer procCloseClipboard.Call()
			return f()
		}
		time.Sleep(30 * time.Millisecond)
	}
	return fmt.Errorf("the clipboard is busy")
}

func clipboardText() (string, bool) {
	text, ok := "", false
	_ = withClipboard(func() error {
		h, _, _ := procGetClipboardData.Call(cfUnicodeText)
		if h == 0 {
			return nil
		}
		p, _, _ := procGlobalLock.Call(h)
		if p == 0 {
			return nil
		}
		defer procGlobalUnlock.Call(h)
		size, _, _ := procGlobalSize.Call(h)
		units := unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), size/2)
		n := 0
		for n < len(units) && units[n] != 0 {
			n++
		}
		text, ok = string(utf16.Decode(units[:n])), true
		return nil
	})
	return text, ok
}

func setClipboardText(text string) error {
	units := append(utf16.Encode([]rune(text)), 0)
	return withClipboard(func() error {
		procEmptyClipboard.Call()
		h, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(units)*2))
		if h == 0 {
			return fmt.Errorf("GlobalAlloc failed")
		}
		p, _, _ := procGlobalLock.Call(h)
		if p == 0 {
			return fmt.Errorf("GlobalLock failed")
		}
		copy(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), len(units)), units)
		procGlobalUnlock.Call(h)
		if r, _, err := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
			return fmt.Errorf("SetClipboardData failed: %v", err)
		}
		return nil
	})
}

func unsafePointer(p *point) unsafe.Pointer { return unsafe.Pointer(p) }
