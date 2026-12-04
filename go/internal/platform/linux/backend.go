//go:build linux

// Package linux implements the Computer Use backend for Linux desktops:
// AT-SPI for the accessibility tree and semantic actions, Mutter RemoteDesktop
// (GNOME) or the RemoteDesktop portal (other Wayland compositors) or XTEST (X11)
// for input, and X11 or the Screenshot portal for captures.
package linux

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb/xproto"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

type Backend struct {
	session *dbus.Conn
	a       *atspi
	x       *x11
	wayland bool
	desktop string

	// trusted remembers an app without an accessibility tree that the GNOME
	// overview just brought to the front; AT-SPI cannot confirm it.
	trustedMu sync.Mutex
	trusted   struct {
		pid   int32
		until time.Time
	}

	sinkOnce sync.Once
	sink     inputSink
	sinkErr  error
}

func New() (*Backend, error) {
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		session = nil
	}
	b := &Backend{
		session: session,
		a:       newATSPI(session),
		x:       newX11(),
		wayland: os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland",
		desktop: os.Getenv("XDG_CURRENT_DESKTOP"),
	}
	// Apps started from now on expose their accessibility trees. This does not
	// start a screen reader (see atspi.enable).
	if !b.a.enabled() {
		_ = b.a.enable()
	}
	return b, nil
}

func (b *Backend) Name() string {
	if b.wayland {
		return "linux-wayland"
	}
	return "linux-x11"
}

func (b *Backend) OSVersion() string {
	name := "Linux"
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				name = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			}
		}
	}
	var u syscall.Utsname
	if syscall.Uname(&u) == nil {
		name += " (kernel " + utsString(u.Release[:]) + ")"
	}
	if b.desktop != "" {
		name += ", " + b.desktop
	}
	return name
}

func utsString(b []int8) string {
	var sb strings.Builder
	for _, c := range b {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}

func (b *Backend) Permissions(prompt bool) core.PermissionStatus {
	if prompt && !b.a.enabled() {
		_ = b.a.enable()
	}
	if prompt {
		// Persist the toolkit accessibility setting so apps expose trees after re-login too.
		_ = exec.Command("gsettings", "set", "org.gnome.desktop.interface", "toolkit-accessibility", "true").Run()
	}
	_, busErr := b.a.bus()
	return core.PermissionStatus{
		AccessibilityTrusted:   busErr == nil && b.a.enabled(),
		ScreenRecordingTrusted: b.x != nil || b.session != nil,
	}
}

func (b *Backend) Notes() []string {
	var notes []string
	if b.wayland {
		notes = append(notes,
			"Wayland: element frames of native Wayland apps are window-relative, so prefer element_index actions over coordinates taken from frames.",
			"Wayland: keyboard and pointer input go to the focused window; bring the target app to the front for coordinate clicks and key presses.",
			"Wayland: screenshots of native Wayland apps cover the whole desktop; coordinates in them are global screen coordinates.")
	}
	return notes
}

func (b *Backend) FrameReliability() string {
	if b.wayland {
		return "low"
	}
	return "high"
}

// ---- Apps ----

func (b *Backend) ListApps(includeBackground bool) ([]core.AppInfo, error) {
	type entry struct {
		atspiName string
		windows   int
	}
	entries := map[int32]*entry{}
	get := func(pid int32) *entry {
		if e, ok := entries[pid]; ok {
			return e
		}
		e := &entry{}
		entries[pid] = e
		return e
	}
	counts := b.a.windowCounts()
	for bus, pid := range b.a.appBuses() {
		e := get(pid)
		e.windows = counts[pid]
		if v, err := b.a.prop(node{bus: bus, path: rootPath}, ifAccessible, "Name"); err == nil {
			e.atspiName, _ = v.Value().(string)
		}
	}
	if b.x != nil {
		for _, w := range b.x.clients() {
			if w.pid > 0 {
				get(w.pid).windows++
			}
		}
	}
	procs := map[int32]procInfo{}
	for _, pid := range listPIDs() {
		p, ok := readProc(pid)
		if !ok {
			continue
		}
		if _, known := entries[pid]; known || p.desktop != "" {
			get(pid)
			procs[pid] = p
		}
	}
	activePID, hasActive := b.activePID()
	var apps []core.AppInfo
	for pid, e := range entries {
		p, ok := procs[pid]
		if !ok {
			if p, ok = readProc(pid); !ok {
				continue
			}
		}
		app := appInfo(p, e.atspiName, e.windows, hasActive && pid == activePID)
		if !includeBackground && app.ActivationPolicy == "prohibited" {
			continue
		}
		apps = append(apps, app)
	}
	sort.Slice(apps, func(i, j int) bool {
		ki := strings.ToLower(apps[i].Name()) + fmt.Sprintf("-%d", apps[i].PID)
		kj := strings.ToLower(apps[j].Name()) + fmt.Sprintf("-%d", apps[j].PID)
		return ki < kj
	})
	return apps, nil
}

func (b *Backend) App(pid int32) (core.AppInfo, bool) {
	p, ok := readProc(pid)
	if !ok {
		return core.AppInfo{}, false
	}
	name := ""
	windows := 0
	if root, ok := b.a.appRoot(pid); ok {
		if v, err := b.a.prop(root, ifAccessible, "Name"); err == nil {
			name, _ = v.Value().(string)
		}
		windows = len(b.a.children(root))
	}
	if b.x != nil {
		windows += len(b.x.windowsOf(pid))
	}
	active, has := b.activePID()
	return appInfo(p, name, windows, has && active == pid), true
}

func (b *Backend) activePID() (int32, bool) {
	if b.x != nil {
		if w, ok := b.x.activeWindow(); ok {
			for _, c := range b.x.clients() {
				if c.id == w && c.pid > 0 {
					return c.pid, true
				}
			}
		}
	}
	return b.a.activeApp()
}

func (b *Backend) Frontmost() core.FrontmostAppState {
	pid, ok := b.activePID()
	if !ok {
		return core.FrontmostAppState{}
	}
	st := core.FrontmostAppState{PID: &pid}
	if app, ok := b.App(pid); ok {
		st.LocalizedName = app.LocalizedName
		st.BundleIdentifier = app.BundleIdentifier
	}
	return st
}

func (b *Backend) Cursor() (core.Point, bool) {
	if b.x == nil || b.wayland {
		// Wayland does not expose the global pointer position to clients.
		return core.Point{}, false
	}
	return b.x.pointer()
}

func (b *Backend) Activate(pid int32) error {
	if front, ok := b.activePID(); ok && front == pid {
		return nil
	}
	if b.x != nil && !b.wayland {
		if ws := b.x.windowsOf(pid); len(ws) > 0 {
			if err := b.x.activate(ws[0].id); err != nil {
				return err
			}
			if b.waitFront(pid) {
				return nil
			}
		}
	}
	// GrabFocus and the "activate" action may answer true without raising the
	// window, so every attempt is verified against the real active window.
	windows, _ := b.a.windows(pid)
	for _, w := range windows {
		var ok bool
		_ = b.a.call(w, ifComponent+".GrabFocus", &ok)
		if b.waitFront(pid) {
			return nil
		}
	}
	if b.trustedFront(pid) {
		return nil
	}
	if b.wayland {
		if err := b.activateViaOverview(pid); err == nil {
			if _, accessible := b.a.appRoot(pid); !accessible {
				// No tree to confirm with: trust the overview briefly, as long as
				// no accessible app took the focus instead.
				if _, other := b.activePID(); !other {
					b.trustedMu.Lock()
					b.trusted.pid, b.trusted.until = pid, time.Now().Add(trustWindow)
					b.trustedMu.Unlock()
					return nil
				}
			} else if b.waitFront(pid) {
				return nil
			}
		}
	}
	return core.Errf("Could not bring PID=%d to the front. Keys and coordinate clicks would go to another window, so they were not sent; bring the app to the front, or use element_index actions.", pid)
}

// frontForPointer brings the app to the front for pointer input: click, scroll
// and drag have no delivery option, and global pointer input always reaches
// the frontmost window. Activation is verified, so nothing lands elsewhere.
func (b *Backend) frontForPointer(pid int32) error {
	if b.ensureFront(pid) == nil {
		return nil
	}
	if err := b.Activate(pid); err != nil {
		return err
	}
	return b.ensureFront(pid)
}

const trustWindow = 4 * time.Second

func (b *Backend) trustedFront(pid int32) bool {
	b.trustedMu.Lock()
	ok := b.trusted.pid == pid && time.Now().Before(b.trusted.until)
	b.trustedMu.Unlock()
	if !ok {
		return false
	}
	_, other := b.activePID()
	return !other
}

// waitFront polls until pid owns the active window (AT-SPI updates asynchronously).
func (b *Backend) waitFront(pid int32) bool {
	for i := 0; i < 25; i++ {
		if front, ok := b.activePID(); ok && front == pid {
			return true
		}
		time.Sleep(80 * time.Millisecond)
	}
	return false
}

// ensureFront guards global input (Mutter, portal, XTEST), which always goes to
// the focused window: never type into whatever the user has in front.
func (b *Backend) ensureFront(pid int32) error {
	if front, ok := b.activePID(); ok && front == pid {
		return nil
	}
	if b.trustedFront(pid) {
		return nil
	}
	name := fmt.Sprintf("PID=%d", pid)
	if app, ok := b.App(pid); ok {
		name = app.Name()
	}
	return core.Errf("%s is not the frontmost app, so the input was not sent (it would reach another window). Use delivery=direct to bring it to the front first, or element_index actions.", name)
}

// ---- Accessibility tree ----

func toNodes(ns []node) []platform.Node {
	out := make([]platform.Node, len(ns))
	for i, n := range ns {
		out[i] = n
	}
	return out
}

func (b *Backend) AppWindows(pid int32) ([]platform.Node, error) {
	ws, err := b.a.windows(pid)
	if err != nil {
		return nil, err
	}
	return toNodes(ws), nil
}

func (b *Backend) MenuBar(int32) []platform.Node { return nil }

func (b *Backend) Children(n platform.Node) []platform.Node {
	return toNodes(b.a.children(n.(node)))
}

func (b *Backend) Describe(n platform.Node) platform.NodeInfo { return b.a.describe(n.(node)) }

func (b *Backend) Focused(pid int32) (platform.Node, bool) {
	n, ok := b.a.focused(pid)
	if !ok {
		return nil, false
	}
	return n, true
}

func (b *Backend) SameNode(x, y platform.Node) bool {
	a, ok1 := x.(node)
	c, ok2 := y.(node)
	return ok1 && ok2 && a == c
}

func (b *Backend) DoAction(n platform.Node, action string) (string, error) {
	return b.a.doAction(n.(node), action)
}

func (b *Backend) SetValue(n platform.Node, v core.Value) error { return b.a.setValue(n.(node), v) }

func (b *Backend) Release([]platform.Node) {}

// ---- Windows and capture ----

func windowID(n node) uint32 {
	h := fnv.New32a()
	h.Write([]byte(n.bus + string(n.path)))
	return h.Sum32() | 0x80000000 // high bit marks AT-SPI windows
}

func (b *Backend) ListWindows(pid *int32) ([]core.WindowInfo, error) {
	var out []core.WindowInfo
	withX := map[int32]bool{}
	activeX, _ := xproto.Window(0), false
	if b.x != nil {
		activeX, _ = b.x.activeWindow()
		for _, w := range b.x.clients() {
			if w.pid <= 0 || (pid != nil && w.pid != *pid) || !w.mapped {
				continue
			}
			withX[w.pid] = true
			app, _ := b.App(w.pid)
			out = append(out, core.WindowInfo{
				WindowID: uint32(w.id), PID: w.pid, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier,
				Title: core.StrPtr(w.title), Frame: w.frame, IsOnScreen: true, IsActive: w.id == activeX,
			})
		}
	}
	for bus, p := range b.a.appBuses() {
		if (pid != nil && p != *pid) || withX[p] {
			continue
		}
		app, _ := b.App(p)
		for _, w := range b.a.children(node{bus: bus, path: rootPath}) {
			st := b.a.state(w)
			if !st.has(stateShowing) && !st.has(stateVisible) {
				continue
			}
			info := b.a.describe(w)
			frame := core.Rect{}
			if info.Frame != nil {
				frame = *info.Frame
			}
			out = append(out, core.WindowInfo{
				WindowID: windowID(w), PID: p, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier,
				Title: core.StrPtr(info.Title), Frame: frame, IsOnScreen: st.has(stateShowing), IsActive: st.has(stateActive),
			})
		}
	}
	return out, nil
}

func (b *Backend) CaptureWindow(pid int32, wid *uint32, scale float64) (*core.Capture, error) {
	app, ok := b.App(pid)
	if !ok {
		return nil, core.ErrProcessNotFound(pid)
	}
	if b.x != nil {
		for _, w := range b.x.windowsOf(pid) {
			if wid != nil && uint32(w.id) != *wid {
				continue
			}
			if !w.mapped {
				continue
			}
			img, err := b.x.capture(w)
			if err != nil {
				continue
			}
			info := core.WindowInfo{WindowID: uint32(w.id), PID: pid, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier,
				Title: core.StrPtr(w.title), Frame: w.frame, IsOnScreen: true}
			return finishCapture(img, info, w.frame, scale, "x11")
		}
	}
	if !b.wayland || b.session == nil {
		return nil, core.ErrWindowNotFound(pid, wid)
	}
	// Native Wayland window: capture the whole desktop. On GNOME the Mutter
	// ScreenCast stream is silent; the Screenshot portal flashes the screen and
	// is only the fallback.
	var (
		img     image.Image
		content core.Rect
		via     = "mutter-screencast (full desktop)"
	)
	if s, err := b.inputSink(); err == nil {
		if m, ok := s.(*mutterInput); ok {
			img, content, err = m.Capture()
			if err != nil {
				img = nil
			}
		}
	}
	if img == nil {
		data, err := portalScreenshot(b.session)
		if err != nil {
			return nil, core.Errf("Screenshot portal failed: %v", err)
		}
		if img, err = png.Decode(bytes.NewReader(data)); err != nil {
			return nil, err
		}
		via = "xdg-desktop-portal (full desktop)"
		content = core.Rect{Width: float64(img.Bounds().Dx()), Height: float64(img.Bounds().Dy())}
		if s, err := b.inputSink(); err == nil {
			if r, ok := s.Bounds(); ok && !r.Empty() {
				content = r
			}
		}
	}
	info := core.WindowInfo{WindowID: 0, PID: pid, AppName: app.LocalizedName, BundleIdentifier: app.BundleIdentifier, Frame: content, IsOnScreen: true}
	if ws, _ := b.a.windows(pid); len(ws) > 0 {
		d := b.a.describe(ws[0])
		info.Title = core.StrPtr(d.Title)
		info.WindowID = windowID(ws[0])
		info.IsActive = b.a.state(ws[0]).has(stateActive)
	}
	return finishCapture(img, info, content, scale, via)
}

func finishCapture(img image.Image, info core.WindowInfo, content core.Rect, scale float64, backend string) (*core.Capture, error) {
	eff := core.EffectiveScale(img.Bounds().Dx(), scale, 1280)
	img = core.ScaleImage(img, eff)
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
			PixelWidth: img.Bounds().Dx(), PixelHeight: img.Bounds().Dy(), CaptureBackend: backend,
		},
		PNG: data,
	}, nil
}

// ---- Input ----

func (b *Backend) inputSink() (inputSink, error) {
	b.sinkOnce.Do(func() {
		if b.wayland {
			if m := newMutterInput(b.session); m != nil {
				b.sink = m
				return
			}
			if p := newPortalInput(b.session); p != nil {
				b.sink = p
				return
			}
			b.sinkErr = core.ErrInvalidArgument("No input method available: this Wayland compositor offers neither Mutter RemoteDesktop nor the RemoteDesktop portal.")
			return
		}
		if b.x != nil && b.x.xtest {
			b.sink = xtestSink{x: b.x}
			return
		}
		b.sinkErr = core.ErrInvalidArgument("No input method available: the X server lacks the XTEST extension.")
	})
	return b.sink, b.sinkErr
}

func pause() { time.Sleep(12 * time.Millisecond) }

func (b *Backend) Click(pid int32, p core.Point, button core.MouseButton, count int) error {
	if err := b.frontForPointer(pid); err != nil {
		return err
	}
	s, err := b.inputSink()
	if err != nil {
		return err
	}
	if err := s.MoveTo(p); err != nil {
		return err
	}
	pause()
	code := evdevButton(button)
	for i := 0; i < count; i++ {
		if err := s.Button(code, true); err != nil {
			return err
		}
		pause()
		if err := s.Button(code, false); err != nil {
			return err
		}
		time.Sleep(40 * time.Millisecond)
	}
	return nil
}

func (b *Backend) Scroll(pid int32, dir core.ScrollDirection, amount int, at *core.Point) (core.ScrollResult, error) {
	if err := b.frontForPointer(pid); err != nil {
		return core.ScrollResult{}, err
	}
	s, err := b.inputSink()
	if err != nil {
		return core.ScrollResult{}, err
	}
	if at != nil {
		if err := s.MoveTo(*at); err != nil {
			return core.ScrollResult{}, err
		}
		pause()
	}
	// One discrete wheel step scrolls about three lines in GTK and Qt.
	steps := int32(max(1, (amount+2)/3))
	vertical := dir == core.ScrollUp || dir == core.ScrollDown
	if dir == core.ScrollUp || dir == core.ScrollLeft {
		steps = -steps
	}
	if err := s.Axis(vertical, steps); err != nil {
		return core.ScrollResult{}, err
	}
	r := core.ScrollResult{Strategy: "eventInjection", TargetPoint: at}
	if vertical {
		r.DeltaY = -steps
	} else {
		r.DeltaX = -steps
	}
	return r, nil
}

func (b *Backend) Drag(pid int32, from, to core.Point) error {
	if err := b.frontForPointer(pid); err != nil {
		return err
	}
	s, err := b.inputSink()
	if err != nil {
		return err
	}
	if err := s.MoveTo(from); err != nil {
		return err
	}
	pause()
	if err := s.Button(0x110, true); err != nil {
		return err
	}
	const steps = 12
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		if err := s.MoveTo(core.Point{X: from.X + (to.X-from.X)*t, Y: from.Y + (to.Y-from.Y)*t}); err != nil {
			_ = s.Button(0x110, false)
			return err
		}
		time.Sleep(15 * time.Millisecond)
	}
	return s.Button(0x110, false)
}

func (b *Backend) x11WindowOf(pid int32) (xproto.Window, bool) {
	if b.x == nil {
		return 0, false
	}
	if ws := b.x.windowsOf(pid); len(ws) > 0 {
		return ws[0].id, true
	}
	return 0, false
}

func (b *Backend) PressKey(pid int32, key core.KeySpec, delivery core.Delivery) error {
	mods, sym, err := keyChord(key)
	if err != nil {
		return err
	}
	if delivery == core.DeliveryBackground {
		if w, ok := b.x11WindowOf(pid); ok {
			return b.x.sendKey(w, sym, key.Modifiers)
		}
	}
	if err := b.ensureFront(pid); err != nil {
		return err
	}
	s, err := b.inputSink()
	if err != nil {
		return err
	}
	return chord(s, mods, sym)
}

func chord(s inputSink, mods []uint32, sym uint32) error {
	for _, m := range mods {
		if err := s.Keysym(m, true); err != nil {
			return err
		}
	}
	err := s.Keysym(sym, true)
	if err == nil {
		pause()
		err = s.Keysym(sym, false)
	}
	for i := len(mods) - 1; i >= 0; i-- {
		_ = s.Keysym(mods[i], false)
	}
	return err
}

func (b *Backend) TypeText(pid int32, text string, strategy core.TextStrategy, delivery core.Delivery) (core.TypeResult, error) {
	n := len([]rune(text))
	if strategy == core.TextAuto {
		if ok, _ := b.a.insertText(pid, text); ok {
			return core.TypeResult{CharactersSent: n, Strategy: core.TextAuto}, nil
		}
		strategy = core.TextUnicodeEvent
		for _, r := range text {
			if r > 0x7e && r != '\n' && r != '\t' {
				// Non-ASCII may be missing from the keymap; paste it instead.
				strategy = core.TextPasteboard
				break
			}
		}
	}
	if strategy == core.TextPasteboard {
		restored, err := b.paste(pid, text)
		return core.TypeResult{CharactersSent: n, Strategy: core.TextPasteboard, ClipboardRestore: restored}, err
	}
	if delivery == core.DeliveryBackground {
		if w, ok := b.x11WindowOf(pid); ok {
			for _, r := range text {
				if err := b.x.sendKey(w, runeKeysym(r), nil); err != nil {
					return core.TypeResult{}, err
				}
			}
			return core.TypeResult{CharactersSent: n, Strategy: core.TextUnicodeEvent}, nil
		}
	}
	if err := b.ensureFront(pid); err != nil {
		return core.TypeResult{}, err
	}
	s, err := b.inputSink()
	if err != nil {
		return core.TypeResult{}, err
	}
	for _, r := range text {
		if err := chord(s, nil, runeKeysym(r)); err != nil {
			return core.TypeResult{}, err
		}
		time.Sleep(4 * time.Millisecond)
	}
	return core.TypeResult{CharactersSent: n, Strategy: core.TextUnicodeEvent}, nil
}

// paste puts text on the clipboard, sends ctrl+v and restores the old clipboard.
func (b *Backend) paste(pid int32, text string) (bool, error) {
	copyCmd, pasteCmd := []string{"wl-copy"}, []string{"wl-paste", "--no-newline"}
	if !b.wayland {
		copyCmd, pasteCmd = []string{"xclip", "-selection", "clipboard"}, []string{"xclip", "-selection", "clipboard", "-o"}
	}
	if err := b.ensureFront(pid); err != nil {
		return false, err
	}
	if _, err := exec.LookPath(copyCmd[0]); err != nil {
		return false, core.Errf("strategy=pasteboard needs %s installed.", copyCmd[0])
	}
	previous, prevErr := exec.Command(pasteCmd[0], pasteCmd[1:]...).Output()
	cmd := exec.Command(copyCmd[0], copyCmd[1:]...)
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return false, core.Errf("Failed to set the clipboard: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := b.PressKey(pid, core.KeySpec{Modifiers: []string{"ctrl"}, Key: "v", Raw: "v"}, core.DeliveryDirect); err != nil {
		return false, err
	}
	time.Sleep(250 * time.Millisecond)
	if prevErr != nil {
		return false, nil
	}
	restore := exec.Command(copyCmd[0], copyCmd[1:]...)
	restore.Stdin = bytes.NewReader(previous)
	return restore.Run() == nil, nil
}

func (b *Backend) Overlay() core.OverlayRuntime { return nil }

// activateViaOverview focuses a running app on GNOME Wayland the way a person
// would: Super, type the app name, Return. GNOME switches to the existing
// window instead of starting a new instance. GNOME Shell denies FocusApp over
// D-Bus to other programs, so this is the only general way. Set
// COMPUTER_USE_NO_OVERVIEW=1 to disable it.
func (b *Backend) activateViaOverview(pid int32) error {
	if os.Getenv("COMPUTER_USE_NO_OVERVIEW") == "1" || !strings.Contains(strings.ToUpper(b.desktop), "GNOME") {
		return core.ErrUnsupported("Overview activation")
	}
	app, ok := b.App(pid)
	if !ok || app.LocalizedName == nil {
		return core.ErrProcessNotFound(pid)
	}
	s, err := b.inputSink()
	if err != nil {
		return err
	}
	if _, isMutter := s.(*mutterInput); !isMutter {
		return core.ErrUnsupported("Overview activation")
	}
	if b.overviewActive() {
		return core.ErrUnsupported("Overview activation while the overview is open")
	}
	if err := chord(s, nil, 0xffeb); err != nil { // Super_L opens the overview
		return err
	}
	// Type only once the overview is really open: otherwise the text would go
	// to whatever window the user has focused.
	opened := false
	for i := 0; i < 15 && !opened; i++ {
		time.Sleep(60 * time.Millisecond)
		opened = b.overviewActive()
	}
	if !opened {
		return core.ErrUnsupported("Overview activation (the overview did not open)")
	}
	time.Sleep(250 * time.Millisecond)
	for _, r := range *app.LocalizedName {
		if !b.overviewActive() {
			return core.ErrUnsupported("Overview activation (the overview closed)")
		}
		if err := chord(s, nil, runeKeysym(r)); err != nil {
			return err
		}
		time.Sleep(8 * time.Millisecond)
	}
	time.Sleep(600 * time.Millisecond)
	if !b.overviewActive() {
		return core.ErrUnsupported("Overview activation (the overview closed)")
	}
	if err := chord(s, nil, 0xff0d); err != nil { // Return
		return err
	}
	time.Sleep(400 * time.Millisecond)
	if b.overviewActive() {
		_ = chord(s, nil, 0xff1b) // Escape: leave the overview as it was
		return core.ErrUnsupported("Overview activation (no matching app)")
	}
	return nil
}

func (b *Backend) overviewActive() bool {
	if b.session == nil {
		return false
	}
	v, err := b.session.Object("org.gnome.Shell", "/org/gnome/Shell").GetProperty("org.gnome.Shell.OverviewActive")
	if err != nil {
		return false
	}
	on, _ := v.Value().(bool)
	return on
}
