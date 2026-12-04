//go:build windows

package windows

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// worker runs every COM and window-enumeration call on one locked OS thread,
// initialized for the multithreaded apartment as UI Automation clients should be.
type worker struct{ ch chan func() }

func newWorker() (*worker, error) {
	w := &worker{ch: make(chan func())}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
			ready <- err
			return
		}
		ready <- nil
		for f := range w.ch {
			f()
		}
	}()
	return w, <-ready
}

func (w *worker) do(f func()) {
	done := make(chan struct{})
	w.ch <- func() {
		defer close(done)
		f()
	}
	<-done
}

// comObject is any COM interface pointer: its first word points to the vtable.
type comObject struct{ vtbl *[128]uintptr }

func (o *comObject) call(method int, args ...uintptr) uintptr {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[method], all...)
	return r
}

func (o *comObject) release() {
	if o != nil {
		o.call(2)
	}
}

func hresult(r uintptr, what string) error {
	if int32(r) < 0 {
		return fmt.Errorf("%s failed: HRESULT 0x%08X", what, uint32(r))
	}
	return nil
}

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

// VARIANT is 24 bytes on 64-bit Windows; the value starts at offset 8.
type variant struct {
	vt       uint16
	_        [3]uint16
	val      uint64
	reserved uint64
}

const (
	vtEmpty = 0
	vtI4    = 3
	vtR8    = 5
	vtBSTR  = 8
	vtBool  = 11
)

func (v *variant) clear() { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

func (v *variant) str() string {
	if v.vt != vtBSTR {
		return ""
	}
	return bstrString(*(**uint16)(unsafe.Pointer(&v.val)))
}

func (v *variant) boolean() bool { return v.vt == vtBool && int16(v.val) != 0 }

func (v *variant) int() (int32, bool) {
	if v.vt != vtI4 {
		return 0, false
	}
	return int32(v.val), true
}

func (v *variant) float() (float64, bool) {
	if v.vt != vtR8 {
		return 0, false
	}
	return *(*float64)(unsafe.Pointer(&v.val)), true
}

func bstrString(b *uint16) string {
	if b == nil {
		return ""
	}
	return windows.UTF16PtrToString(b)
}

func newBSTR(s string) (*uint16, error) {
	u, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return nil, err
	}
	r, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(u)))
	if r == 0 {
		return nil, fmt.Errorf("SysAllocString failed")
	}
	return *(**uint16)(unsafe.Pointer(&r)), nil
}

func freeBSTR(b *uint16) {
	if b != nil {
		procSysFreeString.Call(uintptr(unsafe.Pointer(b)))
	}
}
