// Package tools implements the 23 MCP tools on top of a platform.Backend.
// Behaviour and response shapes follow Sources/ComputerUseMCP/main.swift.
package tools

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

//go:embed tools.json
var toolsJSON []byte

type Handler struct {
	b       platform.Backend
	session *session
	desktop *core.DesktopSessions
	claims  *core.Claims
	cursor  *core.VirtualCursor
	tools   []json.RawMessage
}

func NewHandler(b platform.Backend) *Handler {
	var tools []json.RawMessage
	if err := json.Unmarshal(toolsJSON, &tools); err != nil {
		panic("invalid embedded tools.json: " + err.Error())
	}
	return &Handler{
		b:       b,
		session: newSession(b),
		desktop: core.NewDesktopSessions(b),
		claims:  core.NewClaims(),
		cursor:  core.NewVirtualCursor(b.Overlay()),
		tools:   tools,
	}
}

func (h *Handler) Tools() []json.RawMessage { return h.tools }

// Shutdown releases the desktop session and hides the overlay.
func (h *Handler) Shutdown() {
	h.desktop.Release()
	h.claims.ReleaseAll()
	h.cursor.EndSession()
}

type result = map[string]any

// settleDelay is how long mutations wait before the post-action snapshot.
const settleDelay = 150 * time.Millisecond

func textResult(summary string, structured any) (result, error) {
	obj, err := toJSONObject(structured)
	if err != nil {
		return nil, err
	}
	return result{
		"content":           []any{map[string]any{"type": "text", "text": summary}},
		"structuredContent": obj,
	}, nil
}

func toJSONObject(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(data, &out)
	return out, err
}

func imageContent(png []byte) map[string]any {
	return map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(png), "mimeType": "image/png"}
}

// resolveApp resolves the "app" argument, or the legacy "pid" argument when allowed.
func (h *Handler) resolveApp(args map[string]any, allowPID bool) (core.AppInfo, string, error) {
	if ident := optString(args, "app"); ident != nil {
		apps, err := h.b.ListApps(true)
		if err != nil {
			return core.AppInfo{}, "", err
		}
		app, err := core.ResolveApp(*ident, apps)
		return app, *ident, err
	}
	if !allowPID {
		_, err := reqString(args, "app")
		return core.AppInfo{}, "", err
	}
	pid, err := reqInt32(args, "pid")
	if err != nil {
		return core.AppInfo{}, "", err
	}
	app, ok := h.b.App(pid)
	if !ok {
		return core.AppInfo{}, "", core.ErrProcessNotFound(pid)
	}
	return app, fmt.Sprintf("PID=%d", pid), nil
}

func (h *Handler) appByPID(pid int32) (core.AppInfo, error) {
	app, ok := h.b.App(pid)
	if !ok {
		return core.AppInfo{}, core.ErrProcessNotFound(pid)
	}
	return app, nil
}

func (h *Handler) guidance(app core.AppInfo, snap *core.Snapshot) core.GuidanceHint {
	id := ""
	if app.BundleIdentifier != nil {
		id = *app.BundleIdentifier
	}
	return core.Guidance(id, app.Name(), snap, h.b.Notes(), h.b.FrameReliability())
}

type appStateResult struct {
	Snapshot       *core.Snapshot            `json:"snapshot"`
	Guidance       core.GuidanceHint         `json:"guidance"`
	Screenshot     *core.CaptureMetadata     `json:"screenshot,omitempty"`
	DesktopSession core.DesktopSessionStatus `json:"desktopSession"`
	VirtualCursor  core.CursorStatus         `json:"virtualCursor"`
}

// stateResponse snapshots an app and renders the Codex-style envelope.
// Mutations skip the screenshot when the app has an accessibility tree: on
// Wayland every capture goes through the portal and flashes the screen.
func (h *Handler) stateResponse(app core.AppInfo, screenshot bool) (result, error) {
	st, err := buildSnapshot(h.b, app, screenshot, h.cursor)
	if err != nil {
		return nil, err
	}
	h.session.store(st)
	g := h.guidance(app, st.snap)
	if st.snap.ElementCount == 0 {
		// Codex-style fallback: no accessibility tree, so work from the screenshot.
		g.FrameReliability = "low"
		g.RecommendedStrategies = append([]string{
			"This app exposes no accessibility tree right now. Work from the screenshot: click with x/y global coordinates (contentRect in the screenshot metadata maps image pixels to screen points), use press_key for shortcuts and type_text for text.",
		}, g.RecommendedStrategies...)
		g.KnownLimitations = append(g.KnownLimitations,
			"No accessibility tree: on Linux, apps started before accessibility was enabled must be restarted once to expose element indices (Chromium/Electron also need --force-renderer-accessibility).")
	}
	envelope := core.RenderEnvelope(st.snap, g, focusedIndex(h.b, st))
	content := []any{map[string]any{"type": "text", "text": envelope}}
	var meta *core.CaptureMetadata
	if st.screenshot != nil {
		content = append(content, imageContent(st.screenshot.PNG))
		m := st.screenshot.Metadata
		meta = &m
	}
	structured, err := toJSONObject(appStateResult{
		Snapshot: st.snap, Guidance: g, Screenshot: meta,
		DesktopSession: h.desktop.Status(), VirtualCursor: h.cursor.Status(),
	})
	if err != nil {
		return nil, err
	}
	return result{"content": content, "structuredContent": structured}, nil
}

// mutationResponse returns the post-action state, or the summary if re-snapshotting fails.
func (h *Handler) mutationResponse(pid int32, appIdent, summary string) (result, error) {
	// Let the app process the event before re-reading its tree (AT-SPI and UIA are asynchronous).
	time.Sleep(settleDelay)
	app, ok := h.b.App(pid)
	if !ok {
		h.session.invalidate(pid)
		return result{"content": []any{map[string]any{"type": "text", "text": core.StaleWarning(appIdent)}}}, nil
	}
	r, err := h.stateResponse(app, false)
	if err != nil {
		return result{"content": []any{map[string]any{"type": "text", "text": summary}}}, nil
	}
	return r, nil
}

// withDelivery activates the target app for direct delivery and optionally restores focus.
func (h *Handler) withDelivery(pid int32, mode core.Delivery, restore bool, fn func() error) error {
	if mode != core.DeliveryDirect {
		return fn()
	}
	before := h.b.Frontmost()
	if err := h.b.Activate(pid); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	err := fn()
	if restore && before.PID != nil && *before.PID != pid {
		time.Sleep(50 * time.Millisecond)
		_ = h.b.Activate(*before.PID)
	}
	return err
}

func (h *Handler) frameReliabilityLow(app core.AppInfo) bool {
	st := h.session.get(app.PID)
	var snap *core.Snapshot
	if st != nil {
		snap = st.snap
	}
	return h.guidance(app, snap).FrameReliability == "low"
}

func (h *Handler) semanticAccuracy(app core.AppInfo) core.CursorAccuracy {
	if h.frameReliabilityLow(app) {
		return core.AccuracyApproximate
	}
	return core.AccuracySemantic
}

// focusTargetPoint is the best-effort screen point for keyboard actions.
func (h *Handler) focusTargetPoint(app core.AppInfo) *core.Point {
	low := h.frameReliabilityLow(app)
	if !low {
		if n, ok := h.b.Focused(app.PID); ok {
			if f := h.b.Describe(n).Frame; f != nil && !f.Empty() {
				c := f.Center()
				return &c
			}
		}
	}
	st := h.session.get(app.PID)
	if st == nil {
		return nil
	}
	if !low {
		for _, e := range st.snap.Elements {
			if e.Settable && e.Frame != nil && e.Role != nil && isTextRole(*e.Role) {
				c := e.Frame.Center()
				return &c
			}
		}
	}
	var anyWindow *core.Element
	for i, e := range st.snap.Elements {
		if e.Role != nil && (*e.Role == "window" || *e.Role == "standard window") && e.Frame != nil {
			if e.WindowIndex == 0 {
				c := e.Frame.Center()
				return &c
			}
			if anyWindow == nil {
				anyWindow = &st.snap.Elements[i]
			}
		}
	}
	if anyWindow != nil {
		c := anyWindow.Frame.Center()
		return &c
	}
	return nil
}

func isTextRole(r string) bool {
	return r == "text field" || r == "text area" || r == "search text field" || r == "combo box"
}

func (h *Handler) record(app core.AppInfo, p *core.Point, kind string, acc core.CursorAccuracy) {
	if p == nil {
		return
	}
	h.cursor.Record(app.PID, app.LocalizedName, *p, kind, acc)
}

// mutate runs the cross-agent claim check and the desktop-session bookkeeping
// before a mutating tool. at narrows the target to the window under that point;
// without it the action goes to the app's front window (keys, text).
func (h *Handler) mutate(tool string, app core.AppInfo, at *core.Point) error {
	if err := h.claims.RequireAccess(app.PID, h.targetWindow(app.PID, at), tool); err != nil {
		return err
	}
	return h.desktop.RecordMutation(tool)
}

// targetWindow returns the window of pid containing at, or its front window.
// Backends list windows front to back.
func (h *Handler) targetWindow(pid int32, at *core.Point) *uint32 {
	wins, err := h.b.ListWindows(&pid)
	if err != nil || len(wins) == 0 {
		return nil
	}
	if at != nil {
		for _, w := range wins {
			if w.IsOnScreen && w.Frame.Contains(*at) {
				id := w.WindowID
				return &id
			}
		}
		return nil
	}
	for _, w := range wins {
		if w.IsActive {
			id := w.WindowID
			return &id
		}
	}
	for _, w := range wins {
		if w.IsOnScreen {
			id := w.WindowID
			return &id
		}
	}
	return nil
}

func frameCenter(r *core.Rect) *core.Point {
	if r == nil {
		return nil
	}
	c := r.Center()
	return &c
}

func centerOf(e core.Element) *core.Point {
	if e.Frame == nil {
		return nil
	}
	c := e.Frame.Center()
	return &c
}

func (h *Handler) Call(name string, args map[string]any) (result, error) {
	switch name {
	case "get_app_state":
		ident, err := reqString(args, "app")
		if err != nil {
			return nil, err
		}
		apps, err := h.b.ListApps(true)
		if err != nil {
			return nil, err
		}
		app, err := core.ResolveApp(ident, apps)
		if err != nil {
			return nil, err
		}
		if err := core.CheckAllowed(app); err != nil {
			return nil, err
		}
		return h.stateResponse(app, true)

	case "acquire_desktop":
		mode := core.DesktopShared
		if s := optString(args, "mode"); s != nil {
			switch core.DesktopMode(*s) {
			case core.DesktopShared, core.DesktopExclusive:
				mode = core.DesktopMode(*s)
			default:
				return nil, core.ErrInvalidArgument("mode must be 'shared' or 'exclusive'.")
			}
		}
		budget := optInt(args, "action_budget")
		if budget != nil && *budget <= 0 {
			return nil, core.ErrInvalidArgument("action_budget must be greater than 0.")
		}
		if name := optString(args, "agent"); name != nil {
			core.SetAgentName(*name)
		}
		var target *int32
		claimSummary := ""
		if optString(args, "app") != nil {
			app, _, err := h.resolveApp(args, false)
			if err != nil {
				return nil, err
			}
			pid := app.PID
			target = &pid
			activate := mode == core.DesktopExclusive
			if a := optBool(args, "activate"); a != nil {
				activate = *a
			}
			if activate {
				if err := h.b.Activate(app.PID); err != nil {
					return nil, core.Errf("Failed to activate %s before acquiring the desktop session.", app.Name())
				}
				time.Sleep(150 * time.Millisecond)
			}
			if claimSummary, err = h.claimTarget(app, args); err != nil {
				return nil, err
			}
		}
		st, err := h.desktop.Acquire(mode, budget)
		if err != nil {
			return nil, err
		}
		if target == nil {
			target = st.CurrentFrontmostPID
		}
		if target == nil {
			target = st.FrontmostPIDAtAcquire
		}
		if target != nil {
			h.cursor.BeginSession(*target)
		}
		return textResult(fmt.Sprintf("Desktop session acquired: %s.%s%s", mode, claimSummary, otherAgents(h.claims.All())), h.desktopStatus(st))

	case "desktop_status":
		st := h.desktop.Status()
		summary := "No active desktop session."
		if st.Active {
			mode := "unknown"
			if st.Mode != nil {
				mode = string(*st.Mode)
			}
			budget := ""
			if st.ActionBudget != nil {
				budget = fmt.Sprintf("/%d", *st.ActionBudget)
			}
			summary = fmt.Sprintf("Desktop session active: %s, actions used %d%s.", mode, st.ActionsUsed, budget)
		} else if st.ExternalExclusiveLock {
			summary = "No local desktop session, but another Computer Use process holds the exclusive desktop lock."
		}
		status := h.desktopStatus(st)
		if len(status.Claims) > 0 {
			summary += "\nClaims:"
			for _, c := range status.Claims {
				summary += "\n- " + describeClaim(c)
			}
		}
		return textResult(summary, status)

	case "release_desktop":
		h.claims.ReleaseAll()
		st := h.desktop.Release()
		h.cursor.EndSession()
		return textResult("Desktop session released.", h.desktopStatus(st))

	case "get_virtual_cursor":
		st := h.cursor.Status()
		return textResult(fmt.Sprintf("Virtual cursor mode: %s, style: %s, trail: %s, buffered marks: %d, desktop overlay: %s / %s, legacy helper: idle.",
			st.Config.Mode, st.Config.Style, onOff(st.Config.ShowTrail), st.TotalMarkCount, st.DesktopOverlayDriver, overlayState(st)), st)

	case "set_virtual_cursor":
		var u core.CursorUpdate
		if s := optString(args, "preset"); s != nil {
			p, err := core.ParseCursorPreset(*s)
			if err != nil {
				return nil, err
			}
			u.Preset = &p
		}
		if s := optString(args, "mode"); s != nil {
			m, err := core.ParseCursorMode(*s)
			if err != nil {
				return nil, err
			}
			u.Mode = &m
		}
		if s := optString(args, "style"); s != nil {
			st, err := core.ParseCursorStyle(*s)
			if err != nil {
				return nil, err
			}
			u.Style = &st
		}
		u.ShowTrail = optBool(args, "show_trail")
		u.TrailLimit = optInt(args, "trail_limit")
		if u.TrailLimit != nil && *u.TrailLimit <= 0 {
			return nil, core.ErrInvalidArgument("trail_limit must be greater than 0.")
		}
		u.MaxAgeSeconds = optDouble(args, "max_age_seconds")
		if u.MaxAgeSeconds != nil && *u.MaxAgeSeconds <= 0 {
			return nil, core.ErrInvalidArgument("max_age_seconds must be greater than 0.")
		}
		if c := optBool(args, "clear"); c != nil {
			u.Clear = *c
		}
		st := h.cursor.Update(u)
		preset := "custom"
		if u.Preset != nil {
			preset = *u.Preset
		}
		return textResult(fmt.Sprintf("Virtual cursor updated: %s, mode %s, style %s, trail %s, max age %ds, desktop overlay %s / %s.",
			preset, st.Config.Mode, st.Config.Style, onOff(st.Config.ShowTrail), int(st.Config.MaxAgeSeconds), st.DesktopOverlayDriver, overlayState(st)), st)

	case "press_key":
		app, ident, err := h.resolveApp(args, false)
		if err != nil {
			return nil, err
		}
		keyArg, err := reqString(args, "key")
		if err != nil {
			return nil, err
		}
		delivery, err := optDelivery(args)
		if err != nil {
			return nil, err
		}
		restore := delivery == core.DeliveryDirect
		if r := optBool(args, "restore_focus"); r != nil {
			restore = *r
		}
		key, err := core.ParseKeySpec(keyArg)
		if err != nil {
			return nil, err
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("press_key", app, nil); err != nil {
			return nil, err
		}
		if err := h.withDelivery(app.PID, delivery, restore, func() error { return h.b.PressKey(app.PID, key, delivery) }); err != nil {
			return nil, err
		}
		h.record(app, h.focusTargetPoint(app), "press_key", core.AccuracyInferred)
		mods := ""
		if len(key.Modifiers) > 0 {
			mods = strings.Join(key.Modifiers, "+") + "+"
		}
		return h.mutationResponse(app.PID, ident, fmt.Sprintf("Pressed %s%s in %s (PID=%d).", mods, key.Raw, app.Name(), app.PID))

	case "doctor":
		prompt := false
		if p := optBool(args, "prompt"); p != nil {
			prompt = *p
		}
		perms := h.b.Permissions(prompt)
		apps, _ := h.b.ListApps(true)
		cfg := core.CurrentAllowlist()
		report := map[string]any{
			"version":              core.Version,
			"macOSVersion":         h.b.OSVersion(),
			"osVersion":            h.b.OSVersion(),
			"platform":             h.b.Name(),
			"permissions":          perms,
			"runningAppCount":      len(apps),
			"allowlistMode":        cfg.Mode,
			"allowedBundleIDCount": len(cfg.AllowedBundleIDs),
			"deniedBundleIDCount":  len(cfg.DeniedBundleIDs),
			"desktopSession":       h.desktop.Status(),
			"virtualCursor":        h.cursor.Status(),
			"notes":                h.b.Notes(),
		}
		ds := h.desktop.Status()
		session := "idle"
		if ds.Active {
			session = "active"
			if ds.Mode != nil {
				session = string(*ds.Mode)
			}
		} else if ds.ExternalExclusiveLock {
			session = "externally locked"
		}
		vc := h.cursor.Status()
		summary := fmt.Sprintf("Computer Use %s (%s)\nAccessibility: %s\nScreen Recording: %s\nRunning apps seen: %d\nAllowlist: %s (allowed: %d, denied: %d)\nDesktop session: %s\nVirtual cursor: %s/%s (trail: %d)",
			core.Version, h.b.Name(), granted(perms.AccessibilityTrusted), granted(perms.ScreenRecordingTrusted), len(apps),
			cfg.Mode, len(cfg.AllowedBundleIDs), len(cfg.DeniedBundleIDs), session, vc.Config.Mode, vc.Config.Style, vc.Config.TrailLimit)
		for _, n := range h.b.Notes() {
			summary += "\nNote: " + n
		}
		return textResult(summary, report)

	case "list_apps":
		include := false
		if v := optBool(args, "includeBackground"); v != nil {
			include = *v
		}
		apps, err := h.b.ListApps(include)
		if err != nil {
			return nil, err
		}
		if apps == nil {
			apps = []core.AppInfo{}
		}
		obj, err := toJSONObject(map[string]any{"apps": apps})
		if err != nil {
			return nil, err
		}
		return result{"content": []any{map[string]any{"type": "text", "text": core.RenderAppList(apps)}}, "structuredContent": obj}, nil

	case "click":
		return h.click(args)
	case "scroll":
		return h.scroll(args)

	case "list_windows":
		if p := optBool(args, "prompt"); p != nil && *p {
			h.b.Permissions(true)
		}
		var pid *int32
		if v, ok := number(args["pid"]); ok {
			p := int32(v)
			pid = &p
		}
		windows, err := h.b.ListWindows(pid)
		if err != nil {
			return nil, err
		}
		if windows == nil {
			windows = []core.WindowInfo{}
		}
		return textResult(fmt.Sprintf("Found %d captureable window(s).", len(windows)), map[string]any{"windows": windows})

	case "capture_window":
		pid, err := reqInt32(args, "pid")
		if err != nil {
			return nil, err
		}
		app, err := h.appByPID(pid)
		if err != nil {
			return nil, err
		}
		if err := core.CheckAllowed(app); err != nil {
			return nil, err
		}
		var wid *uint32
		if v, ok := number(args["windowId"]); ok {
			w := uint32(v)
			wid = &w
		}
		scale := 1.0
		if s := optDouble(args, "scale"); s != nil {
			scale = *s
		}
		if p := optBool(args, "prompt"); p != nil && *p {
			h.b.Permissions(true)
		}
		c, err := h.b.CaptureWindow(pid, wid, scale)
		if err != nil {
			return nil, err
		}
		cfg, marks := h.cursor.MarksFor(pid)
		c = core.AnnotateCapture(c, cfg, marks)
		name := "unknown"
		if c.Metadata.Window.AppName != nil {
			name = *c.Metadata.Window.AppName
		}
		vc := "off"
		if c.Metadata.VirtualCursorApplied {
			vc = "overlayed"
		}
		summary := fmt.Sprintf("Captured window %d from %s as PNG.\nSize: %dx%d, backend: %s, virtual cursor: %s",
			c.Metadata.Window.WindowID, name, c.Metadata.PixelWidth, c.Metadata.PixelHeight, c.Metadata.CaptureBackend, vc)
		meta, err := toJSONObject(c.Metadata)
		if err != nil {
			return nil, err
		}
		return result{
			"content":           []any{map[string]any{"type": "text", "text": summary}, imageContent(c.PNG)},
			"structuredContent": meta,
		}, nil

	case "type_text":
		app, ident, err := h.resolveApp(args, true)
		if err != nil {
			return nil, err
		}
		text, err := reqString(args, "text")
		if err != nil {
			return nil, err
		}
		strategy, err := optStrategy(args)
		if err != nil {
			return nil, err
		}
		delivery, err := optDelivery(args)
		if err != nil {
			return nil, err
		}
		restore := delivery == core.DeliveryDirect
		if r := optBool(args, "restore_focus"); r != nil {
			restore = *r
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("type_text", app, nil); err != nil {
			return nil, err
		}
		var tr core.TypeResult
		err = h.withDelivery(app.PID, delivery, restore, func() error {
			var e error
			tr, e = h.b.TypeText(app.PID, text, strategy, delivery)
			return e
		})
		if err != nil {
			return nil, err
		}
		h.record(app, h.focusTargetPoint(app), "type_text", core.AccuracyInferred)
		return h.mutationResponse(app.PID, ident, fmt.Sprintf("Injected %d character(s) into %s.", tr.CharactersSent, app.Name()))

	case "set_value":
		return h.setValue(args)

	case "stop":
		return textResult("Computer Use acknowledged stop signal.", map[string]any{"stopped": true})

	case "get_allowlist":
		cfg := core.CurrentAllowlist()
		return textResult(fmt.Sprintf("Allowlist mode: %s, allowed: %d, denied: %d", cfg.Mode, len(cfg.AllowedBundleIDs), len(cfg.DeniedBundleIDs)), cfg)

	case "set_allowlist":
		cfg := core.CurrentAllowlist()
		if s := optString(args, "mode"); s != nil {
			switch core.AllowlistMode(*s) {
			case core.AllowAll, core.AllowlistOnly:
				cfg.Mode = core.AllowlistMode(*s)
			default:
				return nil, core.ErrInvalidArgument("mode must be 'allowAll' or 'allowlistOnly'.")
			}
		}
		if list, ok := optStringArray(args, "allowedBundleIDs"); ok {
			cfg.AllowedBundleIDs = list
		}
		if list, ok := optStringArray(args, "deniedBundleIDs"); ok {
			cfg.DeniedBundleIDs = list
		}
		core.SetAllowlist(cfg)
		cfg = core.CurrentAllowlist()
		persist := false
		if p := optBool(args, "persist"); p != nil {
			persist = *p
		}
		suffix := ""
		if persist {
			if err := core.SaveAllowlist(cfg); err != nil {
				return nil, err
			}
			suffix = " (persisted)"
		}
		return textResult(fmt.Sprintf("Allowlist updated. Mode: %s, allowed: %d, denied: %d%s", cfg.Mode, len(cfg.AllowedBundleIDs), len(cfg.DeniedBundleIDs), suffix), cfg)

	case "perform_action", "perform_secondary_action":
		app, ident, err := h.resolveApp(args, false)
		if err != nil {
			return nil, err
		}
		index := optIntCoerced(args, "element_index")
		if index == nil {
			return nil, core.ErrInvalidArgument("Expected 'element_index'.")
		}
		action, err := reqString(args, "action")
		if err != nil {
			return nil, err
		}
		el, err := h.session.resolve(app.PID, *index, app.Name())
		if err != nil {
			return nil, err
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("perform_action", app, centerOf(el.element)); err != nil {
			return nil, err
		}
		node, err := h.liveNode(app.PID, el)
		if err != nil {
			return nil, err
		}
		used, err := h.b.DoAction(node, action)
		if err != nil {
			return nil, err
		}
		h.record(app, centerOf(el.element), "perform_action", h.semanticAccuracy(app))
		return h.mutationResponse(app.PID, ident, fmt.Sprintf("Performed %s on element %d.", used, *index))

	case "drag":
		app, ident, err := h.resolveApp(args, false)
		if err != nil {
			return nil, err
		}
		fx, err := reqDouble(args, "fromX", "from_x")
		if err != nil {
			return nil, err
		}
		fy, err := reqDouble(args, "fromY", "from_y")
		if err != nil {
			return nil, err
		}
		tx, err := reqDouble(args, "toX", "to_x")
		if err != nil {
			return nil, err
		}
		ty, err := reqDouble(args, "toY", "to_y")
		if err != nil {
			return nil, err
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("drag", app, &core.Point{X: fx, Y: fy}); err != nil {
			return nil, err
		}
		from, to := core.Point{X: fx, Y: fy}, core.Point{X: tx, Y: ty}
		h.cursor.Animate(from, core.AccuracyCoordinate, "drag.start", app.PID)
		if err := h.b.Drag(app.PID, from, to); err != nil {
			return nil, err
		}
		h.cursor.Animate(to, core.AccuracyCoordinate, "drag.end", app.PID)
		h.record(app, &from, "drag.start", core.AccuracyCoordinate)
		h.record(app, &to, "drag.end", core.AccuracyCoordinate)
		return h.mutationResponse(app.PID, ident, fmt.Sprintf("Dragged from (%v,%v) to (%v,%v) in %s.", fx, fy, tx, ty, app.Name()))

	case "find_ui_element":
		return h.findUIElement(args)

	case "press_element":
		pid, err := reqInt32(args, "pid")
		if err != nil {
			return nil, err
		}
		windowIndex, err := reqInt(args, "windowIndex")
		if err != nil {
			return nil, err
		}
		path, err := optIntArray(args, "path")
		if err != nil {
			return nil, err
		}
		if path == nil {
			path = []int{}
		}
		action := ""
		if a := optString(args, "action"); a != nil {
			action = *a
		}
		app, err := h.appByPID(pid)
		if err != nil {
			return nil, err
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("press_element", app, nil); err != nil {
			return nil, err
		}
		node, err := locate(h.b, pid, windowIndex, path)
		if err != nil {
			return nil, err
		}
		info := h.b.Describe(node)
		used, err := h.b.DoAction(node, action)
		if err != nil {
			return nil, err
		}
		r := core.UIElementPressResult{PID: pid, AppName: app.LocalizedName, WindowIndex: windowIndex, Path: path,
			Role: core.StrPtr(info.Role), Title: core.StrPtr(info.Title), Action: used}
		return textResult(fmt.Sprintf("Performed %s on %s '%s'.\nLocator: windowIndex=%d, path=%s",
			used, orDefault(r.Role, "unknown role"), orDefault(r.Title, "(untitled)"), windowIndex, core.JoinInts(path)), r)
	}
	return nil, core.Errf("Unknown tool '%s'.", name)
}

// checkInput enforces the allowlist and the accessibility permission for mutating tools.
func (h *Handler) checkInput(app core.AppInfo) error {
	if !h.b.Permissions(false).AccessibilityTrusted {
		return core.ErrMissingAccessibility
	}
	return core.CheckAllowed(app)
}

// liveNode returns the stored handle of a snapshot element, re-resolving by locator if needed.
func (h *Handler) liveNode(pid int32, el resolvedElement) (platform.Node, error) {
	if el.node != nil {
		return el.node, nil
	}
	return locate(h.b, pid, el.element.WindowIndex, el.element.Path)
}

func (h *Handler) click(args map[string]any) (result, error) {
	app, ident, err := h.resolveApp(args, true)
	if err != nil {
		return nil, err
	}
	count := 1
	if c := optInt(args, "click_count"); c != nil {
		count = *c
	}
	if count <= 0 {
		return nil, core.ErrInvalidArgument("click_count must be greater than 0.")
	}
	button, err := optMouseButton(args)
	if err != nil {
		return nil, err
	}

	if index := optIntCoerced(args, "element_index"); index != nil {
		el, err := h.session.resolve(app.PID, *index, app.Name())
		if err != nil {
			return nil, err
		}
		if err := h.checkInput(app); err != nil {
			return nil, err
		}
		if err := h.mutate("click", app, centerOf(el.element)); err != nil {
			return nil, err
		}
		if button != core.ButtonLeft || count != 1 {
			p := centerOf(el.element)
			if p == nil {
				return nil, core.Errf("Element %d does not expose a frame, so non-default coordinate click options are unavailable.", *index)
			}
			h.cursor.Animate(*p, core.AccuracyCoordinate, "click", app.PID)
			if err := h.b.Click(app.PID, *p, button, count); err != nil {
				return nil, err
			}
			h.cursor.Pulse()
			h.record(app, p, "click.element", core.AccuracyCoordinate)
			return h.mutationResponse(app.PID, ident, fmt.Sprintf("Clicked element %d at (%v, %v) using %s x%d.", *index, p.X, p.Y, button, count))
		}
		acc := h.semanticAccuracy(app)
		if p := centerOf(el.element); p != nil {
			h.cursor.Animate(*p, acc, "click.element", app.PID)
		}
		node, err := h.liveNode(app.PID, el)
		if err != nil {
			return nil, err
		}
		if _, err := h.b.DoAction(node, ""); err != nil {
			// Elements without an accessibility action fall back to a coordinate
			// click, but only when frames are global screen coordinates.
			p := centerOf(el.element)
			if p == nil || h.frameReliabilityLow(app) {
				return nil, err
			}
			if cerr := h.b.Click(app.PID, *p, core.ButtonLeft, 1); cerr != nil {
				return nil, err
			}
		}
		h.cursor.Pulse()
		h.record(app, centerOf(el.element), "click.element", acc)
		return h.mutationResponse(app.PID, ident, fmt.Sprintf("Clicked element %d: %s '%s'.", *index,
			orDefault(el.element.Role, "element"), orDefault(el.element.Title, "(untitled)")))
	}

	x, err := reqDouble(args, "x")
	if err != nil {
		return nil, err
	}
	y, err := reqDouble(args, "y")
	if err != nil {
		return nil, err
	}
	if err := h.checkInput(app); err != nil {
		return nil, err
	}
	if err := h.mutate("click", app, &core.Point{X: x, Y: y}); err != nil {
		return nil, err
	}
	p := core.Point{X: x, Y: y}
	h.cursor.Animate(p, core.AccuracyCoordinate, "click", app.PID)
	if err := h.b.Click(app.PID, p, button, count); err != nil {
		return nil, err
	}
	h.cursor.Pulse()
	h.record(app, &p, "click", core.AccuracyCoordinate)
	return h.mutationResponse(app.PID, ident, fmt.Sprintf("Click at (%v, %v) using %s x%d.", x, y, button, count))
}

func (h *Handler) scroll(args map[string]any) (result, error) {
	app, ident, err := h.resolveApp(args, true)
	if err != nil {
		return nil, err
	}
	dir, err := reqDirection(args)
	if err != nil {
		return nil, err
	}
	amount := 3
	if p := optInt(args, "pages"); p != nil {
		amount = *p * 12
	} else if a := optInt(args, "amount"); a != nil {
		amount = *a
	}
	var at *core.Point
	if index := optIntCoerced(args, "element_index"); index != nil {
		el, err := h.session.resolve(app.PID, *index, app.Name())
		if err != nil {
			return nil, err
		}
		at = centerOf(el.element)
	} else {
		x, y := optDouble(args, "x"), optDouble(args, "y")
		if (x == nil) != (y == nil) {
			return nil, core.ErrInvalidArgument("scroll expects both x and y when specifying a target point.")
		}
		if x != nil {
			at = &core.Point{X: *x, Y: *y}
		}
	}
	if err := h.checkInput(app); err != nil {
		return nil, err
	}
	if err := h.mutate("scroll", app, at); err != nil {
		return nil, err
	}
	if at != nil {
		h.cursor.Animate(*at, core.AccuracyCoordinate, "scroll", app.PID)
	}
	r, err := h.b.Scroll(app.PID, dir, amount, at)
	if err != nil {
		return nil, err
	}
	target := r.TargetPoint
	if target == nil {
		target = at
	}
	h.record(app, target, "scroll", core.AccuracyCoordinate)
	return h.mutationResponse(app.PID, ident, fmt.Sprintf("Injected scroll %s x%d into %s.", dir, amount, app.Name()))
}

func (h *Handler) setValue(args map[string]any) (result, error) {
	value, err := reqValue(args, "value")
	if err != nil {
		return nil, err
	}
	var (
		app         core.AppInfo
		ident       string
		node        platform.Node
		windowIndex int
		path        []int
		point       *core.Point
	)
	index := optIntCoerced(args, "element_index")
	if optString(args, "app") != nil && index != nil {
		app, ident, err = h.resolveApp(args, false)
		if err != nil {
			return nil, err
		}
		el, err := h.session.resolve(app.PID, *index, app.Name())
		if err != nil {
			return nil, err
		}
		if node, err = h.liveNode(app.PID, el); err != nil {
			return nil, err
		}
		windowIndex, path, point = el.element.WindowIndex, el.element.Path, centerOf(el.element)
	} else {
		pid, err := reqInt32(args, "pid")
		if err != nil {
			return nil, err
		}
		if windowIndex, err = reqInt(args, "windowIndex"); err != nil {
			return nil, err
		}
		if path, err = optIntArray(args, "path"); err != nil {
			return nil, err
		}
		if path == nil {
			path = []int{}
		}
		if app, err = h.appByPID(pid); err != nil {
			return nil, err
		}
		ident = fmt.Sprintf("PID=%d", pid)
		if node, err = locate(h.b, pid, windowIndex, path); err != nil {
			return nil, err
		}
	}
	if err := h.checkInput(app); err != nil {
		return nil, err
	}
	if err := h.mutate("set_value", app, frameCenter(h.b.Describe(node).Frame)); err != nil {
		return nil, err
	}
	info := h.b.Describe(node)
	if err := h.b.SetValue(node, value); err != nil {
		return nil, err
	}
	h.record(app, point, "set_value", core.AccuracyInferred)
	summary := fmt.Sprintf("Set AXValue on %s '%s'.\nLocator: windowIndex=%d, path=%s",
		orDefault(core.StrPtr(info.Role), "unknown role"), orDefault(core.StrPtr(info.Title), "(untitled)"), windowIndex, core.JoinInts(path))
	return h.mutationResponse(app.PID, ident, summary)
}

func (h *Handler) findUIElement(args map[string]any) (result, error) {
	pid, err := reqInt32(args, "pid")
	if err != nil {
		return nil, err
	}
	app, err := h.appByPID(pid)
	if err != nil {
		return nil, err
	}
	if err := core.CheckAllowed(app); err != nil {
		return nil, err
	}
	lower := func(key string) string {
		if s := optString(args, key); s != nil {
			return strings.ToLower(*s)
		}
		return ""
	}
	role, text, title, value, desc := lower("role"), lower("text"), lower("title"), lower("value"), lower("description")
	maxResults := 10
	if m := optInt(args, "maxResults"); m != nil && *m > 0 {
		maxResults = *m
	}
	allWindows := true
	if a := optBool(args, "allWindows"); a != nil {
		allWindows = *a
	}

	windows, err := h.b.AppWindows(pid)
	if err != nil {
		return nil, err
	}
	searched := windows
	if !allWindows && len(windows) > 0 {
		// Backends return the active window first.
		searched = windows[:1]
	}
	res := core.UIElementQueryResult{PID: pid, AppName: app.LocalizedName, SearchedWindowCount: len(searched), Matches: []core.UIElementInfo{}}
	matches := func(info platform.NodeInfo) bool {
		has := func(field, q string) bool { return q == "" || strings.Contains(strings.ToLower(field), q) }
		if role != "" {
			r := strings.ToLower(info.Role)
			if !strings.Contains(r, strings.TrimPrefix(role, "ax")) && strings.ToLower(info.Subrole) != role {
				return false
			}
		}
		if text != "" && !(has(info.Title, text) || has(info.Value, text) || has(info.Description, text) || has(info.Identifier, text)) {
			return false
		}
		return has(info.Title, title) && has(info.Value, value) && has(info.Description, desc)
	}
	var walk func(n platform.Node, wi int, wtitle *string, path []int, depth int)
	walk = func(n platform.Node, wi int, wtitle *string, path []int, depth int) {
		if len(res.Matches) >= maxResults || res.ScannedElementCount >= maxNodes || depth > maxDepth {
			return
		}
		res.ScannedElementCount++
		info := h.b.Describe(n)
		if matches(info) {
			actions := info.Actions
			if actions == nil {
				actions = []string{}
			}
			res.Matches = append(res.Matches, core.UIElementInfo{
				PID: pid, AppName: app.LocalizedName, WindowIndex: wi, WindowTitle: wtitle, Path: path,
				Role: core.StrPtr(info.Role), Subrole: core.StrPtr(info.Subrole), Title: core.StrPtr(info.Title),
				Value: core.StrPtr(info.Value), ElementDescription: core.StrPtr(info.Description),
				Identifier: core.StrPtr(info.Identifier), Frame: info.Frame, Enabled: info.Enabled, Actions: actions,
			})
		}
		for i, c := range h.b.Children(n) {
			walk(c, wi, wtitle, appendPath(path, i), depth+1)
		}
	}
	for wi, w := range searched {
		walk(w, wi, core.StrPtr(h.b.Describe(w).Title), []int{}, 0)
	}
	summary := fmt.Sprintf("Found %d matching UI element(s) in %s (PID=%d).\nScanned %d element(s) across %d window(s).",
		len(res.Matches), app.Name(), pid, res.ScannedElementCount, res.SearchedWindowCount)
	return textResult(summary, res)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func granted(b bool) string {
	if b {
		return "granted"
	}
	return "missing"
}

func overlayState(st core.CursorStatus) string {
	switch {
	case st.DesktopOverlayVisible:
		return "visible"
	case st.DesktopOverlayReady:
		return "ready"
	}
	return "idle"
}

func orDefault(s *string, def string) string {
	if s == nil || *s == "" {
		return def
	}
	return *s
}
