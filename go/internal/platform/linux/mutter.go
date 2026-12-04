//go:build linux

package linux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// inputSink injects keyboard and pointer events into the compositor.
type inputSink interface {
	Name() string
	Keysym(sym uint32, pressed bool) error
	Button(code int32, pressed bool) error
	Axis(vertical bool, steps int32) error
	MoveTo(p core.Point) error
	// Bounds returns the desktop rectangle covered by the sink.
	Bounds() (core.Rect, bool)
}

// mutterInput drives GNOME's org.gnome.Mutter.RemoteDesktop API, which needs no
// permission dialog for clients on the user's session bus. A ScreenCast stream
// per monitor gives absolute pointer coordinates. The session is closed after
// a short idle period so GNOME's "remote control" indicator does not linger.
type mutterInput struct {
	conn *dbus.Conn

	mu       sync.Mutex
	session  dbus.ObjectPath
	streams  []mutterStream
	lastUsed time.Time
	timer    *time.Timer
}

type mutterStream struct {
	path dbus.ObjectPath
	rect core.Rect
	node uint32 // PipeWire node id, 0 until PipeWireStreamAdded arrives
}

const (
	mutterRD      = "org.gnome.Mutter.RemoteDesktop"
	mutterSC      = "org.gnome.Mutter.ScreenCast"
	mutterIdle    = 20 * time.Second
	mutterTimeout = 5 * time.Second
)

func newMutterInput(conn *dbus.Conn) *mutterInput {
	if conn == nil {
		return nil
	}
	// Probe the service without creating a session.
	var names []string
	if err := conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return nil
	}
	for _, n := range names {
		if n == mutterRD {
			return &mutterInput{conn: conn}
		}
	}
	return nil
}

func (m *mutterInput) Name() string { return "mutter-remote-desktop" }

func (m *mutterInput) call(path dbus.ObjectPath, dest, method string, out any, args ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), mutterTimeout)
	defer cancel()
	c := m.conn.Object(dest, path).CallWithContext(ctx, method, 0, args...)
	if c.Err != nil {
		return c.Err
	}
	if out != nil {
		return c.Store(out)
	}
	return nil
}

// ensure starts the remote desktop session if needed. Callers hold m.mu.
func (m *mutterInput) ensure() error {
	m.lastUsed = time.Now()
	if m.session != "" {
		return nil
	}
	var session dbus.ObjectPath
	if err := m.call("/org/gnome/Mutter/RemoteDesktop", mutterRD, mutterRD+".CreateSession", &session); err != nil {
		return fmt.Errorf("Mutter RemoteDesktop session failed: %w", err)
	}
	idV, err := m.conn.Object(mutterRD, session).GetProperty(mutterRD + ".Session.SessionId")
	if err != nil {
		return err
	}
	id, _ := idV.Value().(string)

	var sc dbus.ObjectPath
	props := map[string]dbus.Variant{"remote-desktop-session-id": dbus.MakeVariant(id)}
	if err := m.call("/org/gnome/Mutter/ScreenCast", mutterSC, mutterSC+".CreateSession", &sc, props); err != nil {
		return fmt.Errorf("Mutter ScreenCast session failed: %w", err)
	}
	var streams []mutterStream
	for _, mon := range m.monitors() {
		var stream dbus.ObjectPath
		opts := map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(uint32(0))}
		if err := m.call(sc, mutterSC, mutterSC+".Session.RecordMonitor", &stream, mon.connector, opts); err != nil {
			continue
		}
		streams = append(streams, mutterStream{path: stream, rect: mon.rect})
	}
	// Each stream announces its PipeWire node right after Start; the node is
	// what silent screenshots read from.
	match := []dbus.MatchOption{dbus.WithMatchInterface(mutterSC + ".Stream"), dbus.WithMatchMember("PipeWireStreamAdded")}
	signals := make(chan *dbus.Signal, 16)
	if err := m.conn.AddMatchSignal(match...); err == nil {
		m.conn.Signal(signals)
		defer func() {
			m.conn.RemoveSignal(signals)
			_ = m.conn.RemoveMatchSignal(match...)
		}()
	}
	if err := m.call(session, mutterRD, mutterRD+".Session.Start", nil); err != nil {
		return fmt.Errorf("Mutter RemoteDesktop start failed: %w", err)
	}
	deadline := time.After(2 * time.Second)
	for pending := len(streams); pending > 0; {
		select {
		case sig := <-signals:
			if sig == nil || sig.Name != mutterSC+".Stream.PipeWireStreamAdded" || len(sig.Body) == 0 {
				continue
			}
			for i := range streams {
				if streams[i].path == sig.Path && streams[i].node == 0 {
					streams[i].node, _ = sig.Body[0].(uint32)
					pending--
				}
			}
		case <-deadline:
			pending = 0
		}
	}
	// Stream parameters (logical position and size) are known after Start.
	for i := range streams {
		if v, err := m.conn.Object(mutterSC, streams[i].path).GetProperty(mutterSC + ".Stream.Parameters"); err == nil {
			if params, ok := v.Value().(map[string]dbus.Variant); ok {
				if pos, ok := params["position"].Value().([]any); ok && len(pos) == 2 {
					streams[i].rect.X = float64(toInt32(pos[0]))
					streams[i].rect.Y = float64(toInt32(pos[1]))
				}
				if size, ok := params["size"].Value().([]any); ok && len(size) == 2 {
					streams[i].rect.Width = float64(toInt32(size[0]))
					streams[i].rect.Height = float64(toInt32(size[1]))
				}
			}
		}
	}
	m.session, m.streams = session, streams
	m.armIdleTimer()
	return nil
}

func toInt32(v any) int32 {
	switch n := v.(type) {
	case int32:
		return n
	case int64:
		return int32(n)
	case uint32:
		return int32(n)
	}
	return 0
}

func (m *mutterInput) armIdleTimer() {
	if m.timer != nil {
		m.timer.Stop()
	}
	m.timer = time.AfterFunc(mutterIdle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if time.Since(m.lastUsed) >= mutterIdle {
			m.stopLocked()
		} else {
			m.armIdleTimer()
		}
	})
}

func (m *mutterInput) stopLocked() {
	if m.session != "" {
		_ = m.call(m.session, mutterRD, mutterRD+".Session.Stop", nil)
	}
	m.session, m.streams = "", nil
}

type monitor struct {
	connector string
	rect      core.Rect
}

// monitors reads the logical monitor layout from DisplayConfig.
func (m *mutterInput) monitors() []monitor {
	type monSpec struct{ Connector, Vendor, Product, Serial string }
	type mode struct {
		ID              string
		Width, Height   int32
		Refresh         float64
		PreferredScale  float64
		SupportedScales []float64
		Props           map[string]dbus.Variant
	}
	type physical struct {
		Spec  monSpec
		Modes []mode
		Props map[string]dbus.Variant
	}
	type logical struct {
		X, Y      int32
		Scale     float64
		Transform uint32
		Primary   bool
		Monitors  []monSpec
		Props     map[string]dbus.Variant
	}
	var (
		serial uint32
		phys   []physical
		logs   []logical
		props  map[string]dbus.Variant
	)
	ctx, cancel := context.WithTimeout(context.Background(), mutterTimeout)
	defer cancel()
	c := m.conn.Object("org.gnome.Mutter.DisplayConfig", "/org/gnome/Mutter/DisplayConfig").
		CallWithContext(ctx, "org.gnome.Mutter.DisplayConfig.GetCurrentState", 0)
	if c.Err != nil || c.Store(&serial, &phys, &logs, &props) != nil {
		return []monitor{{connector: ""}}
	}
	var out []monitor
	for _, l := range logs {
		if len(l.Monitors) == 0 {
			continue
		}
		mon := monitor{connector: l.Monitors[0].Connector, rect: core.Rect{X: float64(l.X), Y: float64(l.Y)}}
		if l.Primary {
			out = append([]monitor{mon}, out...)
		} else {
			out = append(out, mon)
		}
	}
	if len(out) == 0 {
		return []monitor{{connector: ""}}
	}
	return out
}

func (m *mutterInput) Keysym(sym uint32, pressed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensure(); err != nil {
		return err
	}
	return m.call(m.session, mutterRD, mutterRD+".Session.NotifyKeyboardKeysym", nil, sym, pressed)
}

func (m *mutterInput) Button(code int32, pressed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensure(); err != nil {
		return err
	}
	return m.call(m.session, mutterRD, mutterRD+".Session.NotifyPointerButton", nil, code, pressed)
}

func (m *mutterInput) Axis(vertical bool, steps int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensure(); err != nil {
		return err
	}
	axis := uint32(1)
	if vertical {
		axis = 0
	}
	return m.call(m.session, mutterRD, mutterRD+".Session.NotifyPointerAxisDiscrete", nil, axis, steps)
}

func (m *mutterInput) MoveTo(p core.Point) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensure(); err != nil {
		return err
	}
	if len(m.streams) == 0 {
		return errors.New("no screen cast stream for absolute pointer motion")
	}
	target := m.streams[0]
	for _, s := range m.streams {
		r := s.rect
		if p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.Width && p.Y < r.Y+r.Height {
			target = s
			break
		}
	}
	return m.call(m.session, mutterRD, mutterRD+".Session.NotifyPointerMotionAbsolute", nil,
		string(target.path), p.X-target.rect.X, p.Y-target.rect.Y)
}

func (m *mutterInput) Bounds() (core.Rect, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensure(); err != nil || len(m.streams) == 0 {
		return core.Rect{}, false
	}
	r := m.streams[0].rect
	minX, minY, maxX, maxY := r.X, r.Y, r.X+r.Width, r.Y+r.Height
	for _, s := range m.streams[1:] {
		minX = min(minX, s.rect.X)
		minY = min(minY, s.rect.Y)
		maxX = max(maxX, s.rect.X+s.rect.Width)
		maxY = max(maxY, s.rect.Y+s.rect.Height)
	}
	return core.Rect{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}, true
}

func (m *mutterInput) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.timer != nil {
		m.timer.Stop()
	}
	m.stopLocked()
}

// Capture grabs one frame of every monitor from the ScreenCast streams through
// GStreamer's pipewiresrc. Unlike the Screenshot portal it does not flash the
// screen or play the shutter sound. It returns the desktop and its logical rect.
func (m *mutterInput) Capture() (image.Image, core.Rect, error) {
	m.mu.Lock()
	if err := m.ensure(); err != nil {
		m.mu.Unlock()
		return nil, core.Rect{}, err
	}
	streams := append([]mutterStream(nil), m.streams...)
	m.mu.Unlock()
	if _, err := exec.LookPath("gst-launch-1.0"); err != nil {
		return nil, core.Rect{}, errors.New("silent capture needs gst-launch-1.0 with the PipeWire plugin (gstreamer1-plugin-pipewire)")
	}
	type frame struct {
		img  image.Image
		rect core.Rect
	}
	var frames []frame
	for _, st := range streams {
		if st.node == 0 {
			continue
		}
		img, err := pipewireFrame(st.node)
		if err != nil {
			return nil, core.Rect{}, err
		}
		frames = append(frames, frame{img, st.rect})
	}
	if len(frames) == 0 {
		return nil, core.Rect{}, errors.New("no PipeWire stream available for capture")
	}
	if len(frames) == 1 {
		return frames[0].img, frames[0].rect, nil
	}
	// Several monitors: compose them at the scale of the first one.
	bounds := frames[0].rect
	for _, f := range frames[1:] {
		bounds = unionRect(bounds, f.rect)
	}
	scale := float64(frames[0].img.Bounds().Dx()) / frames[0].rect.Width
	canvas := image.NewNRGBA(image.Rect(0, 0, int(bounds.Width*scale), int(bounds.Height*scale)))
	for _, f := range frames {
		img := core.ScaleImage(f.img, f.rect.Width*scale/float64(f.img.Bounds().Dx()))
		at := image.Pt(int((f.rect.X-bounds.X)*scale), int((f.rect.Y-bounds.Y)*scale))
		draw.Draw(canvas, img.Bounds().Sub(img.Bounds().Min).Add(at), img, img.Bounds().Min, draw.Src)
	}
	return canvas, bounds, nil
}

func pipewireFrame(node uint32) (image.Image, error) {
	f, err := os.CreateTemp("", "computer-use-*.png")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gst-launch-1.0", "-q",
		"pipewiresrc", fmt.Sprintf("path=%d", node), "num-buffers=1", "always-copy=true",
		"!", "videoconvert", "!", "pngenc", "!", "filesink", "location="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("pipewire capture failed: %v %s", err, strings.TrimSpace(string(out)))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(data))
}

func unionRect(a, b core.Rect) core.Rect {
	x0, y0 := math.Min(a.X, b.X), math.Min(a.Y, b.Y)
	x1, y1 := math.Max(a.X+a.Width, b.X+b.Width), math.Max(a.Y+a.Height, b.Y+b.Height)
	return core.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}
