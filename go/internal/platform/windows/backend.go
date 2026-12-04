//go:build windows

package windows

import (
	"fmt"
	"image"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

type Backend struct {
	w *worker
	u *uia
}

func New() (*Backend, error) {
	// Per-monitor DPI awareness: window rects, UI Automation frames, cursor
	// positions and captures all use physical pixels.
	procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	w, err := newWorker()
	if err != nil {
		return nil, fmt.Errorf("COM initialization failed: %w", err)
	}
	u, err := newUIA(w)
	if err != nil {
		return nil, err
	}
	return &Backend{w: w, u: u}, nil
}

func (b *Backend) Name() string { return "windows" }

func (b *Backend) OSVersion() string {
	v := windows.RtlGetVersion()
	name := "Windows 10"
	if v.MajorVersion == 10 && v.BuildNumber >= 22000 {
		name = "Windows 11"
	} else if v.MajorVersion != 10 {
		name = "Windows"
	}
	return fmt.Sprintf("%s (%d.%d build %d)", name, v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func (b *Backend) Permissions(bool) core.PermissionStatus {
	// Windows needs no consent for UI Automation, input or window capture
	// (apps running elevated can only be driven from an elevated server).
	return core.PermissionStatus{AccessibilityTrusted: b.u != nil, ScreenRecordingTrusted: true}
}

func (b *Backend) Notes() []string {
	return []string{
		"Windows: frames and x/y coordinates are physical screen pixels.",
		"Windows: background delivery posts window messages, which classic Win32 apps accept; UWP, Chromium and Electron apps may need delivery=direct.",
		"Windows: keyboard shortcuts with modifiers (ctrl+s, alt+f4) need the app in front: use delivery=direct.",
	}
}

func (b *Backend) FrameReliability() string { return "high" }

func (b *Backend) Overlay() core.OverlayRuntime { return nil }

func (b *Backend) MenuBar(int32) []platform.Node { return nil }

// ---- Apps and windows ----

func (b *Backend) windows() []appWindow {
	var ws []appWindow
	b.w.do(func() { ws = appWindows() })
	return ws
}

func (b *Backend) windowsOf(pid int32) []appWindow {
	var out []appWindow
	for _, w := range b.windows() {
		if w.pid == pid {
			out = append(out, w)
		}
	}
	return out
}

// frontPID is the app owning the foreground window (UWP apps resolved through
// their ApplicationFrameHost window).
func (b *Backend) frontPID() (int32, bool) {
	var pid int32
	b.w.do(func() {
		h := foregroundWindow()
		if h == 0 {
			return
		}
		pid, _ = windowPID(h)
		if className(h) == "ApplicationFrameWindow" {
			if cw := findChild(h, "Windows.UI.Core.CoreWindow"); cw != 0 {
				pid, _ = windowPID(cw)
			}
		}
	})
	return pid, pid != 0
}

func (b *Backend) ListApps(includeBackground bool) ([]core.AppInfo, error) {
	counts := map[int32]int{}
	for _, w := range b.windows() {
		counts[w.pid]++
	}
	procs := listProcesses()
	front, _ := b.frontPID()
	var apps []core.AppInfo
	for pid, n := range counts {
		apps = append(apps, appInfoFor(pid, procs[pid].exe, n, pid == front))
	}
	if includeBackground {
		for pid, p := range procs {
			if _, seen := counts[pid]; seen || pid <= 4 {
				continue
			}
			apps = append(apps, appInfoFor(pid, p.exe, 0, false))
		}
	}
	sort.Slice(apps, func(i, j int) bool {
		a, c := strings.ToLower(apps[i].Name()), strings.ToLower(apps[j].Name())
		if a != c {
			return a < c
		}
		return apps[i].PID < apps[j].PID
	})
	return apps, nil
}

func (b *Backend) App(pid int32) (core.AppInfo, bool) {
	procs := listProcesses()
	p, ok := procs[pid]
	if !ok {
		return core.AppInfo{}, false
	}
	front, _ := b.frontPID()
	return appInfoFor(pid, p.exe, len(b.windowsOf(pid)), pid == front), true
}

func (b *Backend) Frontmost() core.FrontmostAppState {
	pid, ok := b.frontPID()
	if !ok {
		return core.FrontmostAppState{}
	}
	st := core.FrontmostAppState{PID: &pid}
	if app, ok := b.App(pid); ok {
		st.LocalizedName, st.BundleIdentifier = app.LocalizedName, app.BundleIdentifier
	}
	return st
}

func (b *Backend) Cursor() (core.Point, bool) { return cursorPos() }

func (b *Backend) Activate(pid int32) error {
	if front, ok := b.frontPID(); ok && front == pid {
		return nil
	}
	ws := b.windowsOf(pid)
	if len(ws) == 0 {
		return core.Errf("PID=%d has no window to bring to the front.", pid)
	}
	h := ws[0].h
	b.w.do(func() {
		if isIconic(h) {
			procShowWindow.Call(uintptr(h), swRestore)
		}
		// Windows lets the process that sent the last input change the
		// foreground window: send a no-op mouse event, then attach to the
		// foreground thread for good measure.
		_ = sendInputs(mouseEvent(0x0001, 0)) // MOUSEEVENTF_MOVE by (0, 0)
		_, fgThread := windowPID(foregroundWindow())
		self := windows.GetCurrentThreadId()
		if fgThread != 0 && fgThread != self {
			procAttachThreadInput.Call(uintptr(self), uintptr(fgThread), 1)
			defer procAttachThreadInput.Call(uintptr(self), uintptr(fgThread), 0)
		}
		procSetForegroundWindow.Call(uintptr(h))
		procBringWindowToTop.Call(uintptr(h))
	})
	for i := 0; i < 20; i++ {
		if front, ok := b.frontPID(); ok && front == pid {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return core.Errf("Could not bring PID=%d to the front.", pid)
}

func (b *Backend) ListWindows(pid *int32) ([]core.WindowInfo, error) {
	fg := foregroundWindow()
	apps := map[int32]core.AppInfo{}
	var out []core.WindowInfo
	for _, w := range b.windows() {
		if pid != nil && w.pid != *pid {
			continue
		}
		app, ok := apps[w.pid]
		if !ok {
			app, _ = b.App(w.pid)
			apps[w.pid] = app
		}
		out = append(out, core.WindowInfo{
			WindowID: uint32(w.h), PID: w.pid, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier,
			Title: core.StrPtr(w.title), Frame: w.frame, IsOnScreen: !isIconic(w.h), IsActive: w.h == fg,
		})
	}
	return out, nil
}

func (b *Backend) CaptureWindow(pid int32, wid *uint32, scale float64) (*core.Capture, error) {
	app, ok := b.App(pid)
	if !ok {
		return nil, core.ErrProcessNotFound(pid)
	}
	for _, w := range b.windowsOf(pid) {
		if wid != nil && uint32(w.h) != *wid {
			continue
		}
		img, err := captureWindow(w.h)
		if err != nil {
			return nil, core.Errf("Window capture failed: %v", err)
		}
		info := core.WindowInfo{WindowID: uint32(w.h), PID: pid, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier,
			Title: core.StrPtr(w.title), Frame: w.frame, IsOnScreen: !isIconic(w.h), IsActive: w.h == foregroundWindow()}
		return finishCapture(img, info, w.frame, scale)
	}
	return nil, core.ErrWindowNotFound(pid, wid)
}

func finishCapture(img image.Image, info core.WindowInfo, content core.Rect, scale float64) (*core.Capture, error) {
	img = core.ScaleImage(img, core.EffectiveScale(img.Bounds().Dx(), scale, 1280))
	data, err := encodePNG(img)
	if err != nil {
		return nil, err
	}
	pointPixel := 1.0
	if content.Width > 0 {
		pointPixel = float64(img.Bounds().Dx()) / content.Width
	}
	return &core.Capture{
		Metadata: core.CaptureMetadata{
			Window: info, RequestedScale: scale, PointPixelScale: pointPixel, ContentRect: content,
			PixelWidth: img.Bounds().Dx(), PixelHeight: img.Bounds().Dy(), CaptureBackend: "printwindow",
		},
		PNG: data,
	}, nil
}

// ---- Accessibility tree ----

func toNodes(es []*element) []platform.Node {
	out := make([]platform.Node, len(es))
	for i, e := range es {
		out[i] = e
	}
	return out
}

func (b *Backend) AppWindows(pid int32) ([]platform.Node, error) {
	var out []*element
	for _, w := range b.windowsOf(pid) {
		if e, ok := b.u.fromHandle(w.h); ok {
			out = append(out, e)
		}
	}
	return toNodes(out), nil
}

func (b *Backend) Children(n platform.Node) []platform.Node {
	return toNodes(b.u.children(n.(*element)))
}

func (b *Backend) Describe(n platform.Node) platform.NodeInfo { return b.u.describe(n.(*element)) }

func (b *Backend) Focused(pid int32) (platform.Node, bool) {
	e, ok := b.u.focused()
	if !ok {
		return nil, false
	}
	var owner int32
	b.w.do(func() { owner = e.pid() })
	if owner != pid {
		b.u.release([]*element{e})
		return nil, false
	}
	return e, true
}

func (b *Backend) SameNode(x, y platform.Node) bool {
	a, ok1 := x.(*element)
	c, ok2 := y.(*element)
	return ok1 && ok2 && b.u.same(a, c)
}

func (b *Backend) DoAction(n platform.Node, action string) (string, error) {
	return b.u.doAction(n.(*element), action)
}

func (b *Backend) SetValue(n platform.Node, v core.Value) error { return b.u.setValue(n.(*element), v) }

func (b *Backend) Release(nodes []platform.Node) {
	es := make([]*element, 0, len(nodes))
	for _, n := range nodes {
		if e, ok := n.(*element); ok {
			es = append(es, e)
		}
	}
	b.u.release(es)
}

// ---- Input ----
// When the app is in front, input goes through SendInput like a real user.
// Otherwise it is posted to the target window, which leaves the user's
// pointer and focus alone.

func (b *Backend) isFront(pid int32) bool {
	front, ok := b.frontPID()
	return ok && front == pid
}

func (b *Backend) windowAt(pid int32, p core.Point) (hwnd, error) {
	ws := b.windowsOf(pid)
	for _, w := range ws {
		f := w.frame
		if p.X >= f.X && p.Y >= f.Y && p.X < f.X+f.Width && p.Y < f.Y+f.Height {
			return w.h, nil
		}
	}
	if len(ws) == 0 {
		return 0, core.Errf("PID=%d has no window.", pid)
	}
	return 0, core.Errf("Point (%v, %v) is outside the windows of PID=%d.", p.X, p.Y, pid)
}

func pause() { time.Sleep(15 * time.Millisecond) }

func (b *Backend) Click(pid int32, p core.Point, button core.MouseButton, count int) error {
	down, up, msgDown, msgUp, msgDbl, mk := buttonFlags(button)
	if b.isFront(pid) {
		if err := setCursor(p); err != nil {
			return err
		}
		pause()
		for i := 0; i < count; i++ {
			if err := sendInputs(mouseEvent(down, 0), mouseEvent(up, 0)); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
		}
		return nil
	}
	top, err := b.windowAt(pid, p)
	if err != nil {
		return err
	}
	var h hwnd
	var x, y int32
	b.w.do(func() { h, x, y = childAt(top, p) })
	lp := makeLParam(x, y)
	if err := post(h, 0x0200, 0, lp); err != nil { // WM_MOUSEMOVE
		return err
	}
	for i := 0; i < count; i++ {
		msg := msgDown
		if i%2 == 1 {
			msg = msgDbl
		}
		if err := post(h, msg, mk, lp); err != nil {
			return err
		}
		if err := post(h, msgUp, 0, lp); err != nil {
			return err
		}
	}
	return nil
}

func (b *Backend) Scroll(pid int32, dir core.ScrollDirection, amount int, at *core.Point) (core.ScrollResult, error) {
	steps := int32(max(1, (amount+2)/3))
	vertical := dir == core.ScrollUp || dir == core.ScrollDown
	delta := steps * 120 // WHEEL_DELTA per notch; positive is up or right
	if dir == core.ScrollDown || dir == core.ScrollLeft {
		delta = -delta
	}
	res := core.ScrollResult{Strategy: "eventInjection", TargetPoint: at}
	if vertical {
		res.DeltaY = delta / 120
	} else {
		res.DeltaX = delta / 120
	}
	if b.isFront(pid) {
		if at != nil {
			if err := setCursor(*at); err != nil {
				return res, err
			}
			pause()
		}
		flag := uint32(mouseWheel)
		if !vertical {
			flag = mouseHWheel
		}
		return res, sendInputs(mouseEvent(flag, delta))
	}
	p := core.Point{}
	if at != nil {
		p = *at
	} else if ws := b.windowsOf(pid); len(ws) > 0 {
		p = ws[0].frame.Center()
	}
	top, err := b.windowAt(pid, p)
	if err != nil {
		return res, err
	}
	var h hwnd
	b.w.do(func() { h, _, _ = childAt(top, p) })
	msg := uint32(0x020A) // WM_MOUSEWHEEL
	if !vertical {
		msg = 0x020E // WM_MOUSEHWHEEL
	}
	return res, post(h, msg, uintptr(uint16(int16(delta)))<<16, makeLParam(int32(p.X), int32(p.Y)))
}

func (b *Backend) Drag(pid int32, from, to core.Point) error {
	const steps = 12
	lerp := func(i int) core.Point {
		t := float64(i) / steps
		return core.Point{X: from.X + (to.X-from.X)*t, Y: from.Y + (to.Y-from.Y)*t}
	}
	if b.isFront(pid) {
		if err := setCursor(from); err != nil {
			return err
		}
		pause()
		if err := sendInputs(mouseEvent(mouseLeftDown, 0)); err != nil {
			return err
		}
		for i := 1; i <= steps; i++ {
			_ = setCursor(lerp(i))
			time.Sleep(15 * time.Millisecond)
		}
		return sendInputs(mouseEvent(mouseLeftUp, 0))
	}
	top, err := b.windowAt(pid, from)
	if err != nil {
		return err
	}
	var h hwnd
	b.w.do(func() { h, _, _ = childAt(top, from) })
	client := func(p core.Point) uintptr {
		pt := point{int32(p.X), int32(p.Y)}
		procScreenToClient.Call(uintptr(h), uintptr(unsafePointer(&pt)))
		return makeLParam(pt.X, pt.Y)
	}
	if err := post(h, 0x0201, 0x1, client(from)); err != nil { // WM_LBUTTONDOWN
		return err
	}
	for i := 1; i <= steps; i++ {
		_ = post(h, 0x0200, 0x1, client(lerp(i))) // WM_MOUSEMOVE with MK_LBUTTON
		time.Sleep(15 * time.Millisecond)
	}
	return post(h, 0x0202, 0, client(to)) // WM_LBUTTONUP
}

func (b *Backend) PressKey(pid int32, key core.KeySpec, delivery core.Delivery) error {
	vk, charMods, ok := keyVK(key.Key)
	if !ok {
		return core.Errf("Unknown key: '%s'. See docs for supported key names.", key.Raw)
	}
	mods := append([]string{}, key.Modifiers...)
	for _, m := range charMods {
		if !contains(mods, m) {
			mods = append(mods, m)
		}
	}
	if b.isFront(pid) {
		return sendInputs(chordInputs(mods, vk)...)
	}
	if delivery == core.DeliveryDirect {
		return core.Errf("PID=%d is not the frontmost app, so the key was not sent.", pid)
	}
	if len(mods) > 0 {
		return core.ErrInvalidArgument("Keys with modifiers cannot be posted to a background window on Windows. Use delivery=direct.")
	}
	ws := b.windowsOf(pid)
	if len(ws) == 0 {
		return core.Errf("PID=%d has no window.", pid)
	}
	var target hwnd
	b.w.do(func() { target = focusWindow(ws[0].h) })
	return postKey(target, vk)
}

func (b *Backend) TypeText(pid int32, text string, strategy core.TextStrategy, delivery core.Delivery) (core.TypeResult, error) {
	n := len([]rune(text))
	if strategy == core.TextPasteboard {
		restored, err := b.paste(pid, text)
		return core.TypeResult{CharactersSent: n, Strategy: core.TextPasteboard, ClipboardRestore: restored}, err
	}
	if b.isFront(pid) {
		var ins []input
		for _, unit := range utf16.Encode([]rune(strings.ReplaceAll(text, "\r\n", "\n"))) {
			switch unit {
			case '\n':
				ins = append(ins, vkInput(0x0D, false), vkInput(0x0D, true))
			case '\t':
				ins = append(ins, vkInput(0x09, false), vkInput(0x09, true))
			default:
				ins = append(ins, unicodeInput(unit, false), unicodeInput(unit, true))
			}
		}
		return core.TypeResult{CharactersSent: n, Strategy: core.TextUnicodeEvent}, sendInputs(ins...)
	}
	if delivery == core.DeliveryDirect {
		return core.TypeResult{}, core.Errf("PID=%d is not the frontmost app, so the text was not sent.", pid)
	}
	ws := b.windowsOf(pid)
	if len(ws) == 0 {
		return core.TypeResult{}, core.Errf("PID=%d has no window.", pid)
	}
	var target hwnd
	b.w.do(func() { target = focusWindow(ws[0].h) })
	return core.TypeResult{CharactersSent: n, Strategy: core.TextUnicodeEvent}, postText(target, text)
}

// paste puts text on the clipboard, pastes it and restores the previous text.
func (b *Backend) paste(pid int32, text string) (bool, error) {
	previous, hadText := clipboardText()
	if err := setClipboardText(text); err != nil {
		return false, core.Errf("Failed to set the clipboard: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if b.isFront(pid) {
		if err := sendInputs(chordInputs([]string{"ctrl"}, 'V')...); err != nil {
			return false, err
		}
	} else {
		ws := b.windowsOf(pid)
		if len(ws) == 0 {
			return false, core.Errf("PID=%d has no window.", pid)
		}
		var target hwnd
		b.w.do(func() { target = focusWindow(ws[0].h) })
		if err := post(target, 0x0302, 0, 0); err != nil { // WM_PASTE
			return false, err
		}
	}
	time.Sleep(250 * time.Millisecond)
	if !hadText {
		return false, nil
	}
	return setClipboardText(previous) == nil, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
