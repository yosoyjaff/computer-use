//go:build windows

package windows

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procEnumWindows                   = user32.NewProc("EnumWindows")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procIsIconic                      = user32.NewProc("IsIconic")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	procGetClassNameW                 = user32.NewProc("GetClassNameW")
	procGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procGetWindowLongPtrW             = user32.NewProc("GetWindowLongPtrW")
	procGetWindow                     = user32.NewProc("GetWindow")
	procFindWindowExW                 = user32.NewProc("FindWindowExW")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop              = user32.NewProc("BringWindowToTop")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procAttachThreadInput             = user32.NewProc("AttachThreadInput")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procSetCursorPos                  = user32.NewProc("SetCursorPos")
	procSendInput                     = user32.NewProc("SendInput")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procGetGUIThreadInfo              = user32.NewProc("GetGUIThreadInfo")
	procScreenToClient                = user32.NewProc("ScreenToClient")
	procChildWindowFromPointEx        = user32.NewProc("ChildWindowFromPointEx")
	procMapVirtualKeyW                = user32.NewProc("MapVirtualKeyW")
	procVkKeyScanW                    = user32.NewProc("VkKeyScanW")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procPrintWindow                   = user32.NewProc("PrintWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procOpenClipboard                 = user32.NewProc("OpenClipboard")
	procCloseClipboard                = user32.NewProc("CloseClipboard")
	procEmptyClipboard                = user32.NewProc("EmptyClipboard")
	procGetClipboardData              = user32.NewProc("GetClipboardData")
	procSetClipboardData              = user32.NewProc("SetClipboardData")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procBitBlt             = gdi32.NewProc("BitBlt")

	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")

	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procVariantClear     = oleaut32.NewProc("VariantClear")

	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procGlobalSize   = kernel32.NewProc("GlobalSize")
)

type hwnd uintptr

type rect struct{ Left, Top, Right, Bottom int32 }

type point struct{ X, Y int32 }

// packPoint passes a POINT by value: an 8-byte struct travels in one register.
func packPoint(x, y int32) uintptr { return uintptr(uint32(x)) | uintptr(uint32(y))<<32 }

const (
	gwlExStyle       = ^uintptr(19) // -20
	wsExToolWindow   = 0x00000080
	wsExAppWindow    = 0x00040000
	wsExNoActivate   = 0x08000000
	gwOwner          = 4
	swRestore        = 9
	dwmwaCloaked     = 14
	pwRenderFull     = 2
	cwpSkipInvisible = 0x1
	cwpSkipDisabled  = 0x2
	cwpSkipTransp    = 0x4
	cfUnicodeText    = 13
	gmemMoveable     = 0x2
)

func windowText(h hwnd) string {
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(h))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

func className(h hwnd) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func windowPID(h hwnd) (pid int32, tid uint32) {
	var p uint32
	t, _, _ := procGetWindowThreadProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&p)))
	return int32(p), uint32(t)
}

func windowRect(h hwnd) rect {
	var r rect
	procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r
}

func isVisible(h hwnd) bool {
	r, _, _ := procIsWindowVisible.Call(uintptr(h))
	return r != 0
}

func isIconic(h hwnd) bool {
	r, _, _ := procIsIconic.Call(uintptr(h))
	return r != 0
}

func isCloaked(h hwnd) bool {
	var cloaked uint32
	r, _, _ := procDwmGetWindowAttribute.Call(uintptr(h), dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	return r == 0 && cloaked != 0
}

func exStyle(h hwnd) uintptr {
	s, _, _ := procGetWindowLongPtrW.Call(uintptr(h), gwlExStyle)
	return s
}

func owner(h hwnd) hwnd {
	o, _, _ := procGetWindow.Call(uintptr(h), gwOwner)
	return hwnd(o)
}

func foregroundWindow() hwnd {
	h, _, _ := procGetForegroundWindow.Call()
	return hwnd(h)
}

func findChild(parent hwnd, class string) hwnd {
	c, _ := windows.UTF16PtrFromString(class)
	h, _, _ := procFindWindowExW.Call(uintptr(parent), 0, uintptr(unsafe.Pointer(c)), 0)
	return hwnd(h)
}

var (
	enumCallback = syscall.NewCallback(func(h, _ uintptr) uintptr {
		enumOut = append(enumOut, hwnd(h))
		return 1
	})
	enumOut []hwnd
)

// topLevelWindows lists top-level windows in z-order (front first).
// Callers serialize through the backend worker, so enumOut needs no lock.
func topLevelWindows() []hwnd {
	enumOut = enumOut[:0]
	procEnumWindows.Call(enumCallback, 0)
	return append([]hwnd(nil), enumOut...)
}
