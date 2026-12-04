//go:build linux

package linux

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

const (
	portalDest = "org.freedesktop.portal.Desktop"
	portalPath = dbus.ObjectPath("/org/freedesktop/portal/desktop")
)

func token() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "cu" + hex.EncodeToString(b[:])
}

// portalRequest calls a portal method that answers through a Request object and
// waits for its Response signal (the user may have to confirm a dialog).
func portalRequest(conn *dbus.Conn, method string, wait time.Duration, args func(handleToken string) []any) (map[string]dbus.Variant, error) {
	names := conn.Names()
	if len(names) == 0 {
		return nil, errors.New("no unique D-Bus name")
	}
	sender := strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_")
	tok := token()
	reqPath := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + tok)

	match := []dbus.MatchOption{
		dbus.WithMatchObjectPath(reqPath),
		dbus.WithMatchInterface("org.freedesktop.portal.Request"),
		dbus.WithMatchMember("Response"),
	}
	if err := conn.AddMatchSignal(match...); err != nil {
		return nil, err
	}
	defer conn.RemoveMatchSignal(match...)
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)

	if c := conn.Object(portalDest, portalPath).Call(method, 0, args(tok)...); c.Err != nil {
		return nil, c.Err
	}
	deadline := time.After(wait)
	for {
		select {
		case sig := <-ch:
			if sig.Path != reqPath || len(sig.Body) < 2 {
				continue
			}
			code, _ := sig.Body[0].(uint32)
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			switch code {
			case 0:
				return results, nil
			case 1:
				return nil, fmt.Errorf("%s was cancelled or denied by the user", method)
			default:
				return nil, fmt.Errorf("%s failed", method)
			}
		case <-deadline:
			return nil, fmt.Errorf("timeout waiting for %s", method)
		}
	}
}

// portalScreenshot takes a non-interactive full-desktop screenshot. GNOME asks
// once for permission and remembers the answer.
func portalScreenshot(conn *dbus.Conn) ([]byte, error) {
	res, err := portalRequest(conn, "org.freedesktop.portal.Screenshot.Screenshot", 90*time.Second, func(tok string) []any {
		return []any{"", map[string]dbus.Variant{
			"handle_token": dbus.MakeVariant(tok),
			"interactive":  dbus.MakeVariant(false),
		}}
	})
	if err != nil {
		return nil, err
	}
	uri, _ := res["uri"].Value().(string)
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return nil, fmt.Errorf("unexpected screenshot URI %q", uri)
	}
	data, err := os.ReadFile(u.Path)
	if err != nil {
		return nil, err
	}
	// The portal saves into the user's Pictures folder; remove our temporary copy.
	_ = os.Remove(u.Path)
	return data, nil
}

// portalInput uses org.freedesktop.portal.RemoteDesktop for compositors other
// than GNOME (KDE, wlroots). The first start shows a dialog; the restore token
// is saved so later sessions start without asking.
type portalInput struct {
	conn    *dbus.Conn
	mu      sync.Mutex
	session dbus.ObjectPath
	streams []portalStream
}

type portalStream struct {
	node uint32
	rect core.Rect
}

func newPortalInput(conn *dbus.Conn) *portalInput {
	if conn == nil {
		return nil
	}
	v, err := conn.Object(portalDest, portalPath).GetProperty("org.freedesktop.portal.RemoteDesktop.AvailableDeviceTypes")
	if err != nil {
		return nil
	}
	if types, _ := v.Value().(uint32); types&3 == 0 {
		return nil
	}
	return &portalInput{conn: conn}
}

func (p *portalInput) Name() string { return "xdg-desktop-portal-remote-desktop" }

func restoreTokenPath() string {
	return filepath.Join(core.ConfigDir(), "remote-desktop-restore-token")
}

func (p *portalInput) ensure() error {
	if p.session != "" {
		return nil
	}
	res, err := portalRequest(p.conn, "org.freedesktop.portal.RemoteDesktop.CreateSession", 30*time.Second, func(tok string) []any {
		return []any{map[string]dbus.Variant{
			"handle_token":         dbus.MakeVariant(tok),
			"session_handle_token": dbus.MakeVariant(token()),
		}}
	})
	if err != nil {
		return err
	}
	handle, _ := res["session_handle"].Value().(string)
	session := dbus.ObjectPath(handle)

	devOpts := func(tok string) []any {
		o := map[string]dbus.Variant{
			"handle_token": dbus.MakeVariant(tok),
			"types":        dbus.MakeVariant(uint32(3)), // keyboard | pointer
			"persist_mode": dbus.MakeVariant(uint32(2)),
		}
		if t, err := os.ReadFile(restoreTokenPath()); err == nil && len(t) > 0 {
			o["restore_token"] = dbus.MakeVariant(strings.TrimSpace(string(t)))
		}
		return []any{session, o}
	}
	if _, err := portalRequest(p.conn, "org.freedesktop.portal.RemoteDesktop.SelectDevices", 30*time.Second, devOpts); err != nil {
		return err
	}
	_, _ = portalRequest(p.conn, "org.freedesktop.portal.ScreenCast.SelectSources", 30*time.Second, func(tok string) []any {
		return []any{session, map[string]dbus.Variant{
			"handle_token": dbus.MakeVariant(tok),
			"types":        dbus.MakeVariant(uint32(1)),
			"multiple":     dbus.MakeVariant(true),
		}}
	})
	started, err := portalRequest(p.conn, "org.freedesktop.portal.RemoteDesktop.Start", 120*time.Second, func(tok string) []any {
		return []any{session, "", map[string]dbus.Variant{"handle_token": dbus.MakeVariant(tok)}}
	})
	if err != nil {
		return err
	}
	if t, ok := started["restore_token"].Value().(string); ok && t != "" {
		_ = core.WriteFileAtomic(restoreTokenPath(), []byte(t))
	}
	if raw, ok := started["streams"].Value().([][]any); ok {
		for _, s := range raw {
			if len(s) != 2 {
				continue
			}
			st := portalStream{}
			st.node, _ = s[0].(uint32)
			if props, ok := s[1].(map[string]dbus.Variant); ok {
				if pos, ok := props["position"].Value().([]any); ok && len(pos) == 2 {
					st.rect.X, st.rect.Y = float64(toInt32(pos[0])), float64(toInt32(pos[1]))
				}
				if size, ok := props["size"].Value().([]any); ok && len(size) == 2 {
					st.rect.Width, st.rect.Height = float64(toInt32(size[0])), float64(toInt32(size[1]))
				}
			}
			p.streams = append(p.streams, st)
		}
	}
	p.session = session
	return nil
}

func (p *portalInput) notify(method string, args ...any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensure(); err != nil {
		return err
	}
	full := append([]any{p.session, map[string]dbus.Variant{}}, args...)
	return p.conn.Object(portalDest, portalPath).Call("org.freedesktop.portal.RemoteDesktop."+method, 0, full...).Err
}

func state(pressed bool) uint32 {
	if pressed {
		return 1
	}
	return 0
}

func (p *portalInput) Keysym(sym uint32, pressed bool) error {
	return p.notify("NotifyKeyboardKeysym", int32(sym), state(pressed))
}

func (p *portalInput) Button(code int32, pressed bool) error {
	return p.notify("NotifyPointerButton", code, state(pressed))
}

func (p *portalInput) Axis(vertical bool, steps int32) error {
	axis := uint32(1)
	if vertical {
		axis = 0
	}
	return p.notify("NotifyPointerAxisDiscrete", axis, steps)
}

func (p *portalInput) MoveTo(pt core.Point) error {
	p.mu.Lock()
	if err := p.ensure(); err != nil {
		p.mu.Unlock()
		return err
	}
	if len(p.streams) == 0 {
		p.mu.Unlock()
		return errors.New("the RemoteDesktop portal did not provide a screen stream for absolute pointer motion")
	}
	target := p.streams[0]
	for _, s := range p.streams {
		r := s.rect
		if pt.X >= r.X && pt.Y >= r.Y && pt.X < r.X+r.Width && pt.Y < r.Y+r.Height {
			target = s
			break
		}
	}
	p.mu.Unlock()
	return p.notify("NotifyPointerMotionAbsolute", target.node, pt.X-target.rect.X, pt.Y-target.rect.Y)
}

func (p *portalInput) Bounds() (core.Rect, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session == "" || len(p.streams) == 0 {
		return core.Rect{}, false
	}
	r := p.streams[0].rect
	return r, true
}
