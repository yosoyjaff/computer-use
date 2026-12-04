//go:build linux

package linux

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// x11 talks to the X server: a real X11 session, or Xwayland for X11 apps
// running under a Wayland compositor.
type x11 struct {
	mu     sync.Mutex
	conn   *xgb.Conn
	root   xproto.Window
	atoms  map[string]xproto.Atom
	xtest  bool
	keymap map[xproto.Keysym]xproto.Keycode
	minKC  xproto.Keycode
}

func newX11() *x11 {
	if os.Getenv("DISPLAY") == "" {
		return nil
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil
	}
	setup := xproto.Setup(conn)
	x := &x11{conn: conn, root: setup.DefaultScreen(conn).Root, atoms: map[string]xproto.Atom{}, minKC: setup.MinKeycode}
	x.xtest = xtest.Init(conn) == nil
	x.loadKeymap(setup)
	return x
}

func (x *x11) atom(name string) xproto.Atom {
	if a, ok := x.atoms[name]; ok {
		return a
	}
	r, err := xproto.InternAtom(x.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	x.atoms[name] = r.Atom
	return r.Atom
}

func (x *x11) prop(w xproto.Window, name string, typ xproto.Atom) []byte {
	r, err := xproto.GetProperty(x.conn, false, w, x.atom(name), typ, 0, 1<<16).Reply()
	if err != nil || r == nil {
		return nil
	}
	return r.Value
}

func le32(b []byte, i int) uint32 {
	return uint32(b[i]) | uint32(b[i+1])<<8 | uint32(b[i+2])<<16 | uint32(b[i+3])<<24
}

type x11Window struct {
	id     xproto.Window
	pid    int32
	title  string
	frame  core.Rect
	mapped bool
}

// clients lists managed top-level windows from _NET_CLIENT_LIST_STACKING (topmost last).
func (x *x11) clients() []x11Window {
	x.mu.Lock()
	defer x.mu.Unlock()
	data := x.prop(x.root, "_NET_CLIENT_LIST_STACKING", xproto.AtomWindow)
	if data == nil {
		data = x.prop(x.root, "_NET_CLIENT_LIST", xproto.AtomWindow)
	}
	var out []x11Window
	for i := 0; i+4 <= len(data); i += 4 {
		w := xproto.Window(le32(data, i))
		win := x11Window{id: w}
		if p := x.prop(w, "_NET_WM_PID", xproto.AtomCardinal); len(p) >= 4 {
			win.pid = int32(le32(p, 0))
		}
		if t := x.prop(w, "_NET_WM_NAME", x.atom("UTF8_STRING")); len(t) > 0 {
			win.title = string(t)
		} else if t := x.prop(w, "WM_NAME", xproto.AtomString); len(t) > 0 {
			win.title = string(t)
		}
		if attrs, err := xproto.GetWindowAttributes(x.conn, w).Reply(); err == nil {
			win.mapped = attrs.MapState == xproto.MapStateViewable
		}
		if geo, err := xproto.GetGeometry(x.conn, xproto.Drawable(w)).Reply(); err == nil {
			if tr, err := xproto.TranslateCoordinates(x.conn, w, x.root, 0, 0).Reply(); err == nil {
				win.frame = core.Rect{X: float64(tr.DstX), Y: float64(tr.DstY), Width: float64(geo.Width), Height: float64(geo.Height)}
			}
		}
		out = append(out, win)
	}
	return out
}

func (x *x11) activeWindow() (xproto.Window, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	data := x.prop(x.root, "_NET_ACTIVE_WINDOW", xproto.AtomWindow)
	if len(data) < 4 {
		return 0, false
	}
	w := xproto.Window(le32(data, 0))
	return w, w != 0
}

func (x *x11) windowsOf(pid int32) []x11Window {
	var out []x11Window
	active, _ := x.activeWindow()
	all := x.clients()
	for i := len(all) - 1; i >= 0; i-- { // topmost first
		w := all[i]
		if w.pid != pid {
			continue
		}
		if w.id == active {
			out = append([]x11Window{w}, out...)
		} else {
			out = append(out, w)
		}
	}
	return out
}

func (x *x11) activate(w xproto.Window) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	data := xproto.ClientMessageDataUnionData32New([]uint32{2, uint32(xproto.TimeCurrentTime), 0, 0, 0})
	ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: x.atom("_NET_ACTIVE_WINDOW"), Data: data}
	mask := uint32(xproto.EventMaskSubstructureRedirect | xproto.EventMaskSubstructureNotify)
	return xproto.SendEventChecked(x.conn, false, x.root, mask, string(ev.Bytes())).Check()
}

func (x *x11) pointer() (core.Point, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	r, err := xproto.QueryPointer(x.conn, x.root).Reply()
	if err != nil {
		return core.Point{}, false
	}
	return core.Point{X: float64(r.RootX), Y: float64(r.RootY)}, true
}

// capture grabs a window's pixels. Windows are redirected by the compositor,
// so this works for occluded windows too.
func (x *x11) capture(w x11Window) (image.Image, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	width, height := uint16(w.frame.Width), uint16(w.frame.Height)
	if width == 0 || height == 0 {
		return nil, errors.New("window has no size")
	}
	r, err := xproto.GetImage(x.conn, xproto.ImageFormatZPixmap, xproto.Drawable(w.id), 0, 0, width, height, 0xffffffff).Reply()
	if err != nil {
		// Fall back to the visible screen area.
		r, err = xproto.GetImage(x.conn, xproto.ImageFormatZPixmap, xproto.Drawable(x.root),
			int16(w.frame.X), int16(w.frame.Y), width, height, 0xffffffff).Reply()
		if err != nil {
			return nil, err
		}
	}
	return bgrxToImage(r.Data, int(width), int(height)), nil
}

func bgrxToImage(data []byte, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	stride := len(data) / max(h, 1)
	for y := 0; y < h; y++ {
		for xx := 0; xx < w; xx++ {
			s := y*stride + xx*4
			if s+3 >= len(data) {
				continue
			}
			d := img.PixOffset(xx, y)
			img.Pix[d], img.Pix[d+1], img.Pix[d+2], img.Pix[d+3] = data[s+2], data[s+1], data[s], 255
		}
	}
	return img
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (x *x11) loadKeymap(setup *xproto.SetupInfo) {
	x.keymap = map[xproto.Keysym]xproto.Keycode{}
	count := byte(setup.MaxKeycode - setup.MinKeycode + 1)
	r, err := xproto.GetKeyboardMapping(x.conn, setup.MinKeycode, count).Reply()
	if err != nil || r.KeysymsPerKeycode == 0 {
		return
	}
	per := int(r.KeysymsPerKeycode)
	for i := 0; i < int(count); i++ {
		for j := 0; j < per && j < 2; j++ {
			ks := r.Keysyms[i*per+j]
			if ks == 0 {
				continue
			}
			if _, ok := x.keymap[ks]; !ok {
				x.keymap[ks] = setup.MinKeycode + xproto.Keycode(i)
			}
		}
	}
}

// keycode returns the keycode for a keysym and whether Shift is needed.
func (x *x11) keycode(sym uint32) (xproto.Keycode, bool, bool) {
	if kc, ok := x.keymap[xproto.Keysym(sym)]; ok {
		shift := sym >= 'A' && sym <= 'Z'
		return kc, shift, true
	}
	if sym >= 'A' && sym <= 'Z' {
		if kc, ok := x.keymap[xproto.Keysym(sym+32)]; ok {
			return kc, true, true
		}
	}
	return 0, false, false
}

// xtestSink injects events with the XTEST extension (real X11 sessions).
type xtestSink struct{ x *x11 }

func (s xtestSink) Name() string { return "xtest" }

func (s xtestSink) fake(typ byte, detail byte, xx, yy int16) error {
	s.x.mu.Lock()
	defer s.x.mu.Unlock()
	return xtest.FakeInputChecked(s.x.conn, typ, detail, 0, s.x.root, xx, yy, 0).Check()
}

func (s xtestSink) Keysym(sym uint32, pressed bool) error {
	kc, _, ok := s.x.keycode(sym)
	if !ok {
		return core.Errf("No keycode for keysym 0x%x in the current keyboard layout.", sym)
	}
	typ := byte(xproto.KeyRelease)
	if pressed {
		typ = xproto.KeyPress
	}
	return s.fake(typ, byte(kc), 0, 0)
}

func (s xtestSink) Button(code int32, pressed bool) error {
	detail := byte(1)
	switch code {
	case 0x111:
		detail = 3
	case 0x112:
		detail = 2
	}
	typ := byte(xproto.ButtonRelease)
	if pressed {
		typ = xproto.ButtonPress
	}
	return s.fake(typ, detail, 0, 0)
}

func (s xtestSink) Axis(vertical bool, steps int32) error {
	button := byte(5) // down
	switch {
	case vertical && steps < 0:
		button = 4
	case !vertical && steps < 0:
		button = 6
	case !vertical:
		button = 7
	}
	n := steps
	if n < 0 {
		n = -n
	}
	for i := int32(0); i < n; i++ {
		if err := s.fake(xproto.ButtonPress, button, 0, 0); err != nil {
			return err
		}
		if err := s.fake(xproto.ButtonRelease, button, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func (s xtestSink) MoveTo(p core.Point) error {
	return s.fake(xproto.MotionNotify, 0, int16(p.X), int16(p.Y))
}

func (s xtestSink) Bounds() (core.Rect, bool) {
	s.x.mu.Lock()
	defer s.x.mu.Unlock()
	geo, err := xproto.GetGeometry(s.x.conn, xproto.Drawable(s.x.root)).Reply()
	if err != nil {
		return core.Rect{}, false
	}
	return core.Rect{Width: float64(geo.Width), Height: float64(geo.Height)}, true
}

// sendKey delivers a synthetic key event straight to a window without
// focusing it or touching the pointer (background delivery on X11).
func (x *x11) sendKey(w xproto.Window, sym uint32, mods []string) error {
	kc, shift, ok := x.keycode(sym)
	if !ok {
		return core.Errf("No keycode for keysym 0x%x in the current keyboard layout.", sym)
	}
	var state uint16
	if shift {
		state |= xproto.ModMaskShift
	}
	for _, m := range mods {
		switch m {
		case "shift":
			state |= xproto.ModMaskShift
		case "ctrl":
			state |= xproto.ModMaskControl
		case "alt":
			state |= xproto.ModMask1
		case "super":
			state |= xproto.ModMask4
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, press := range []bool{true, false} {
		ev := xproto.KeyPressEvent{Detail: kc, Time: xproto.Timestamp(time.Now().UnixMilli()), Root: x.root,
			Event: w, Child: 0, State: state, SameScreen: true}
		var raw []byte
		mask := uint32(xproto.EventMaskKeyPress)
		if press {
			raw = ev.Bytes()
		} else {
			rel := xproto.KeyReleaseEvent(ev)
			raw = rel.Bytes()
			mask = xproto.EventMaskKeyRelease
		}
		if err := xproto.SendEventChecked(x.conn, true, w, mask, string(raw)).Check(); err != nil {
			return err
		}
	}
	return nil
}
