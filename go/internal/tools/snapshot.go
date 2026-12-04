package tools

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"sync"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

const (
	maxDepth = 12
	maxNodes = 3000
)

type appState struct {
	snap       *core.Snapshot
	nodes      map[int]platform.Node
	screenshot *core.Capture
}

// session keeps the latest snapshot per pid, like AppStateSession in Swift.
type session struct {
	mu    sync.Mutex
	b     platform.Backend
	state map[int32]*appState
}

func newSession(b platform.Backend) *session {
	return &session{b: b, state: map[int32]*appState{}}
}

func (s *session) store(st *appState) {
	s.mu.Lock()
	old := s.state[st.snap.PID]
	s.state[st.snap.PID] = st
	s.mu.Unlock()
	if old != nil {
		s.b.Release(nodeList(old.nodes))
	}
}

func (s *session) get(pid int32) *appState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state[pid]
}

func (s *session) invalidate(pid int32) {
	s.mu.Lock()
	old := s.state[pid]
	delete(s.state, pid)
	s.mu.Unlock()
	if old != nil {
		s.b.Release(nodeList(old.nodes))
	}
}

func nodeList(m map[int]platform.Node) []platform.Node {
	out := make([]platform.Node, 0, len(m))
	for _, n := range m {
		out = append(out, n)
	}
	return out
}

type resolvedElement struct {
	node    platform.Node
	element core.Element
}

// resolve finds an element of the latest snapshot by index.
func (s *session) resolve(pid int32, index int, appName string) (resolvedElement, error) {
	st := s.get(pid)
	if st == nil {
		return resolvedElement{}, core.ErrStaleSnapshot(appName)
	}
	for _, e := range st.snap.Elements {
		if e.Index == index {
			return resolvedElement{node: st.nodes[index], element: e}, nil
		}
	}
	return resolvedElement{}, core.Errf("Element index %d not found in snapshot (has %d elements).", index, st.snap.ElementCount)
}

// buildSnapshot walks the accessibility tree of an app into a flat snapshot.
func buildSnapshot(b platform.Backend, app core.AppInfo, withScreenshot bool, cursor *core.VirtualCursor) (*appState, error) {
	if !b.Permissions(false).AccessibilityTrusted {
		return nil, core.ErrMissingAccessibility
	}
	windows, err := b.AppWindows(app.PID)
	if err != nil {
		return nil, err
	}

	var (
		elements []core.Element
		nodes    = map[int]platform.Node{}
		discard  []platform.Node
		title    *string
	)
	var walk func(n platform.Node, windowIndex int, path []int, depth int)
	walk = func(n platform.Node, windowIndex int, path []int, depth int) {
		if len(elements) >= maxNodes || depth > maxDepth {
			discard = append(discard, n)
			return
		}
		info := b.Describe(n)
		if info.Hidden && depth > 0 {
			discard = append(discard, n)
			return
		}
		idx := len(elements)
		elements = append(elements, makeElement(info, idx, depth, windowIndex, path))
		nodes[idx] = n
		for i, child := range b.Children(n) {
			if len(elements) >= maxNodes {
				discard = append(discard, child)
				continue
			}
			walk(child, windowIndex, appendPath(path, i), depth+1)
		}
	}
	for wi, w := range windows {
		if wi == 0 {
			title = core.StrPtr(b.Describe(w).Title)
		}
		if len(elements) >= maxNodes {
			discard = append(discard, w)
			continue
		}
		walk(w, wi, []int{}, 0)
	}
	for i, item := range b.MenuBar(app.PID) {
		if len(elements) >= maxNodes {
			discard = append(discard, item)
			continue
		}
		idx := len(elements)
		elements = append(elements, makeElement(b.Describe(item), idx, 0, -1, []int{i}))
		nodes[idx] = item
	}
	b.Release(discard)

	appID := app.Name()
	if app.BundleIdentifier != nil {
		appID = *app.BundleIdentifier
	}
	appName := app.Name()
	snap := &core.Snapshot{
		App:              appName,
		BundleIdentifier: app.BundleIdentifier,
		PID:              app.PID,
		Revision:         revision(),
		Timestamp:        core.Now(),
		WindowTitle:      title,
		Elements:         elements,
		ElementCount:     len(elements),
	}
	if snap.Elements == nil {
		snap.Elements = []core.Element{}
	}
	snap.FormattedTree = core.FormatTree(appID, appName, app.PID, title, elements)

	st := &appState{snap: snap, nodes: nodes}
	// Without an accessibility tree the screenshot is the only way to see the app.
	if withScreenshot || len(elements) == 0 {
		if c, err := b.CaptureWindow(app.PID, nil, 0.5); err == nil && c != nil {
			cfg, marks := cursor.MarksFor(app.PID)
			st.screenshot = core.AnnotateCapture(c, cfg, marks)
		}
	}
	return st, nil
}

func makeElement(info platform.NodeInfo, index, depth, windowIndex int, path []int) core.Element {
	role := info.Role
	if info.Subrole != "" {
		role = info.Subrole
	}
	actions := info.Actions
	if actions == nil {
		actions = []string{}
	}
	return core.Element{
		Index:              index,
		Depth:              depth,
		Role:               core.StrPtr(role),
		Title:              core.StrPtr(info.Title),
		Value:              core.StrPtr(info.Value),
		ElementDescription: core.StrPtr(info.Description),
		Identifier:         core.StrPtr(info.Identifier),
		Enabled:            info.Enabled,
		Settable:           info.Settable,
		Actions:            actions,
		Frame:              info.Frame,
		WindowIndex:        windowIndex,
		Path:               path,
	}
}

func appendPath(path []int, i int) []int {
	out := make([]int, len(path)+1)
	copy(out, path)
	out[len(path)] = i
	return out
}

func revision() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// locate resolves a legacy windowIndex/path locator against the live tree.
func locate(b platform.Backend, pid int32, windowIndex int, path []int) (platform.Node, error) {
	var current platform.Node
	if windowIndex == -1 {
		items := b.MenuBar(pid)
		if len(path) == 0 || path[0] < 0 || path[0] >= len(items) {
			return nil, core.ErrUIElementNotFound(pid, windowIndex, path)
		}
		current = items[path[0]]
		path = path[1:]
	} else {
		windows, err := b.AppWindows(pid)
		if err != nil {
			return nil, err
		}
		if windowIndex < 0 || windowIndex >= len(windows) {
			return nil, core.ErrUIElementNotFound(pid, windowIndex, path)
		}
		current = windows[windowIndex]
	}
	for _, i := range path {
		children := b.Children(current)
		if i < 0 || i >= len(children) {
			return nil, core.ErrUIElementNotFound(pid, windowIndex, path)
		}
		current = children[i]
	}
	return current, nil
}

// focusedIndex finds the snapshot element that currently has keyboard focus.
func focusedIndex(b platform.Backend, st *appState) *int {
	focused, ok := b.Focused(st.snap.PID)
	if !ok {
		return nil
	}
	for idx, n := range st.nodes {
		if b.SameNode(n, focused) {
			i := idx
			return &i
		}
	}
	info := b.Describe(focused)
	if info.Frame != nil {
		for _, e := range st.snap.Elements {
			if e.Frame != nil && near(*e.Frame, *info.Frame) && (e.Role == nil || *e.Role == info.Role) {
				i := e.Index
				return &i
			}
		}
	}
	return nil
}

func near(a, b core.Rect) bool {
	return math.Abs(a.X-b.X) < 2 && math.Abs(a.Y-b.Y) < 2 && math.Abs(a.Width-b.Width) < 2 && math.Abs(a.Height-b.Height) < 2
}
