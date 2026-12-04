package core

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// CUAVersion is reported in the Codex-style state banner.
var CUAVersion = Version

// StaleWarning is the Codex-compatible message for missing or invalid snapshots.
func StaleWarning(appName string) string {
	return fmt.Sprintf("The user changed '%s'. Re-query the latest state with `get_app_state` before sending more actions.", appName)
}

// FormatTree renders the `<app_state>` block exactly like the Swift server.
func FormatTree(appID, appName string, pid int32, windowTitle *string, elements []Element) string {
	var lines []string
	title := "(untitled)"
	if windowTitle != nil {
		title = *windowTitle
	}
	lines = append(lines, fmt.Sprintf("App=%s (pid %d)", appID, pid))
	lines = append(lines, fmt.Sprintf("Window: \"%s\", App: %s.", title, appName))

	for _, e := range elements {
		var b strings.Builder
		b.WriteString(strings.Repeat("\t", e.Depth+1))
		fmt.Fprintf(&b, "%d %s", e.Index, e.RoleOr("element"))
		if e.Title != nil && *e.Title != "" {
			b.WriteString(" " + *e.Title)
		}
		if e.Value != nil && *e.Value != "" {
			v := *e.Value
			if utf8.RuneCountInString(v) > 60 {
				v = string([]rune(v)[:57]) + "..."
			}
			if e.Settable {
				b.WriteString(" (settable) " + v)
			} else {
				b.WriteString(" Value: " + v)
			}
		}
		if e.ElementDescription != nil && *e.ElementDescription != "" {
			b.WriteString(" Description: " + *e.ElementDescription)
		}
		if e.Identifier != nil && *e.Identifier != "" {
			b.WriteString(" ID: " + *e.Identifier)
		}
		if e.Enabled != nil && !*e.Enabled {
			b.WriteString(" (disabled)")
		}
		var secondary []string
		for i, a := range e.Actions {
			// The first action is the primary "press" action and is implied by click.
			if i == 0 && IsPrimaryAction(a) {
				continue
			}
			secondary = append(secondary, FriendlyActionName(a))
		}
		if len(secondary) > 0 {
			b.WriteString(" Secondary Actions: " + strings.Join(secondary, ", "))
		}
		lines = append(lines, b.String())
	}
	return "<app_state>\n" + strings.Join(lines, "\n") + "\n</app_state>"
}

// IsPrimaryAction reports whether an action name is the default activation
// action on any platform (AXPress on macOS, click/press/activate on AT-SPI,
// Invoke on UI Automation).
func IsPrimaryAction(name string) bool {
	switch strings.ToLower(name) {
	case "axpress", "press", "click", "activate", "invoke", "jump", "toggle", "dodefaultaction":
		return true
	}
	return false
}

var friendlyActions = map[string]string{
	"AXPress": "Press", "AXCancel": "Cancel", "AXRaise": "Raise", "AXShowMenu": "Show Menu",
	"AXPick": "Pick", "AXConfirm": "Confirm", "AXIncrement": "Increment", "AXDecrement": "Decrement",
	"AXScrollToVisible": "Scroll To Visible", "AXScrollUpByPage": "Scroll Up",
	"AXScrollDownByPage": "Scroll Down", "AXScrollLeftByPage": "Scroll Left",
	"AXScrollRightByPage": "Scroll Right", "AXZoomWindow": "Zoom Window",
}

// FriendlyActionName turns platform action names into the display form used in
// the Secondary Actions list ("AXShowMenu" -> "Show Menu", "expand or contract" -> "Expand Or Contract").
func FriendlyActionName(action string) string {
	if f, ok := friendlyActions[action]; ok {
		return f
	}
	if strings.HasPrefix(action, "AX") {
		return action[2:]
	}
	words := strings.FieldsFunc(action, func(r rune) bool { return r == ' ' || r == '_' || r == '-' })
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// NormalizeActionName lets clients send either a raw platform action name or
// its friendly form; it returns a comparison key.
func NormalizeActionName(action string) string {
	a := action
	if f, ok := friendlyActions[a]; ok {
		a = f
	} else if strings.HasPrefix(a, "AX") {
		a = a[2:]
	}
	return strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(a))
}

// RenderEnvelope builds the Codex-style text returned by get_app_state and mutations.
func RenderEnvelope(s *Snapshot, g GuidanceHint, focusedIndex *int) string {
	parts := []string{fmt.Sprintf("Computer Use state (CUA App Version: %s)", CUAVersion)}
	if instr := RenderAppSpecificInstructions(g); instr != "" {
		parts = append(parts, instr)
	}
	tree := s.FormattedTree
	if tree == "" {
		id := s.App
		if s.BundleIdentifier != nil {
			id = *s.BundleIdentifier
		}
		tree = fmt.Sprintf("<app_state>\nApp=%s (pid %d)\n</app_state>", id, s.PID)
	}
	parts = append(parts, tree)
	if focusedIndex != nil {
		for _, e := range s.Elements {
			if e.Index == *focusedIndex {
				title := ""
				if e.Title != nil {
					title = " " + *e.Title
				}
				parts = append(parts, fmt.Sprintf("The focused UI element is %d %s%s.", e.Index, e.RoleOr("element"), title))
				break
			}
		}
	}
	return strings.Join(parts, "\n")
}

func RenderAppSpecificInstructions(g GuidanceHint) string {
	if g.Profile == "browser" {
		return "<app_specific_instructions>\n## Browser Computer Use\n\n" +
			"When navigating to a new website or starting a separate web task, prefer opening a new tab instead of reusing the current tab; reuse the current tab only when the user explicitly asks to continue there or when the current page is clearly the right place to continue the existing workflow.\n\n" +
			renderGuidanceBody(g) + "\n</app_specific_instructions>"
	}
	if len(g.RecommendedStrategies) == 0 && len(g.KnownLimitations) == 0 {
		return ""
	}
	return "<app_specific_instructions>\n" + renderGuidanceBody(g) + "\n</app_specific_instructions>"
}

func renderGuidanceBody(g GuidanceHint) string {
	var lines []string
	for _, s := range g.RecommendedStrategies {
		lines = append(lines, "- "+s)
	}
	if len(g.KnownLimitations) > 0 {
		lines = append(lines, "", "Limitations:")
		for _, s := range g.KnownLimitations {
			lines = append(lines, "- "+s)
		}
	}
	return strings.Join(lines, "\n")
}

// RenderAppList renders list_apps text: "Name — id [running, active, launched=YYYY-MM-DD]".
func RenderAppList(apps []AppInfo) string {
	lines := make([]string, 0, len(apps))
	for _, a := range apps {
		name := "(unnamed)"
		if a.LocalizedName != nil {
			name = *a.LocalizedName
		}
		id := "-"
		if a.BundleIdentifier != nil {
			id = *a.BundleIdentifier
		}
		parts := []string{"running"}
		if a.IsActive {
			parts = append(parts, "active")
		}
		if a.LaunchDate != nil {
			parts = append(parts, "launched="+a.LaunchDate.Format("2006-01-02"))
		}
		lines = append(lines, fmt.Sprintf("%s — %s [%s]", name, id, strings.Join(parts, ", ")))
	}
	return strings.Join(lines, "\n")
}
