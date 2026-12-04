package core

import (
	"fmt"
	"strings"
)

type GuidanceHint struct {
	Profile               string   `json:"profile"`
	Summary               string   `json:"summary"`
	RecommendedStrategies []string `json:"recommendedStrategies"`
	KnownLimitations      []string `json:"knownLimitations"`
	Confidence            string   `json:"confidence"`
	FrameReliability      string   `json:"frameReliability"`
}

// Guidance returns app-specific hints. Identifiers cover macOS bundle IDs,
// Linux desktop/app IDs and Windows executable names. platformNotes are
// appended as limitations (for example Wayland restrictions), and
// platformReliability caps frame reliability when the backend cannot report
// trustworthy screen coordinates.
func Guidance(appID, name string, snapshot *Snapshot, platformNotes []string, platformReliability string) GuidanceHint {
	g := baseGuidance(strings.ToLower(appID), strings.ToLower(name), snapshot)
	g.KnownLimitations = append(g.KnownLimitations, platformNotes...)
	if rank(platformReliability) < rank(g.FrameReliability) {
		g.FrameReliability = platformReliability
	}
	return g
}

func rank(r string) int {
	switch r {
	case "low":
		return 0
	case "medium":
		return 1
	case "high":
		return 2
	}
	return 2
}

func baseGuidance(id, name string, snapshot *Snapshot) GuidanceHint {
	if isBrowser(id, name) {
		return GuidanceHint{
			Profile: "browser",
			Summary: "Browser UIs usually expose a rich AX tree. Prefer element_index clicks and direct value setting over raw coordinates.",
			RecommendedStrategies: []string{
				"Use element_index actions first for toolbar buttons, address bar, and page links.",
				"Prefer press_key for global browser shortcuts like ctrl+l, ctrl+f, ctrl+r (cmd on macOS).",
				"When the page AX tree is large, scroll by pages and re-snapshot after major jumps.",
			},
			KnownLimitations: []string{
				"Complex canvas apps and some cross-origin embedded content may expose incomplete AX nodes.",
				"Browser page structure can change after navigation; snapshots should be refreshed aggressively.",
			},
			Confidence:       "high",
			FrameReliability: "high",
		}
	}
	if isFileManager(id, name) {
		return GuidanceHint{
			Profile: "finder",
			Summary: "File managers generally have strong AX coverage. Navigation is most reliable through shortcuts and sidebar/tree elements.",
			RecommendedStrategies: []string{
				"Use the location shortcut (ctrl+l, or cmd+shift+g in Finder) to jump to a path when direct tree navigation is noisy.",
				"Prefer sidebar / outline / row elements over coordinate clicks in content regions.",
				"Re-snapshot after folder navigation because the visible file list refreshes asynchronously.",
			},
			KnownLimitations: []string{
				"Transient sheets and open/save panels can replace the main window AX tree.",
			},
			Confidence:       "high",
			FrameReliability: "high",
		}
	}
	if isJetBrains(id, name) {
		return GuidanceHint{
			Profile: "jetbrains",
			Summary: "JetBrains-based IDEs expose menus and dialogs well, but editor surfaces and custom panes can be sparse.",
			RecommendedStrategies: []string{
				"Prefer menus, dialogs, search panels, and keyboard shortcuts over editor-area coordinate clicks.",
				"Use the Find Action shortcut (ctrl+shift+a, cmd+shift+a on macOS) to reach commands instead of traversing deep trees.",
			},
			KnownLimitations: []string{
				"Code editor canvases and tool windows may have weak AX fidelity.",
				"Drag-and-drop interactions are best-effort.",
			},
			Confidence:       "medium",
			FrameReliability: "medium",
		}
	}
	if isElectronLike(id, name) {
		return GuidanceHint{
			Profile: "electron",
			Summary: "Electron and custom-rendered apps often expose shell chrome but not the full content surface.",
			RecommendedStrategies: []string{
				"Prefer menu items, keyboard shortcuts, and top-level navigation elements.",
				"Use get_app_state frequently; only a subset of the UI may be visible in AX at once.",
				"Prefer type_text with strategy=pasteboard when IME or custom input fields mangle unicode key injection.",
				"Fallback to coordinate clicks only when the target frame is obvious and stable.",
			},
			KnownLimitations: []string{
				"Main content panes, chats, and editors may be missing from AX entirely.",
				"Text injection can fail if the custom input field does not accept synthetic unicode text.",
			},
			Confidence:       "medium",
			FrameReliability: "low",
		}
	}

	settable := 0
	hasWebArea := false
	if snapshot != nil {
		for _, e := range snapshot.Elements {
			if e.Settable {
				settable++
			}
			if e.Role != nil && *e.Role == "web area" {
				hasWebArea = true
			}
		}
	}
	g := GuidanceHint{
		Profile: "native",
		Summary: "This app appears to expose a mostly native Accessibility tree. Use element-index actions first and coordinates only as fallback.",
		RecommendedStrategies: []string{
			"Start from get_app_state and target visible buttons, text fields, rows, and menus via element_index.",
			fmt.Sprintf("Use set_value for editable controls when AXValue is settable (%d settable element(s) in the current snapshot).", settable),
			"Refresh the snapshot after each mutation to avoid stale paths.",
		},
		KnownLimitations: []string{"Custom drawing regions can still hide controls from AX even in otherwise native apps."},
		Confidence:       "high",
		FrameReliability: "high",
	}
	if hasWebArea {
		g.Profile = "web-shell"
		g.KnownLimitations = []string{"Embedded web areas can be large and dynamic; element indices may churn after navigation."}
		g.Confidence = "medium"
		g.FrameReliability = "medium"
	}
	return g
}

func containsAny(s string, markers ...string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func isBrowser(id, name string) bool {
	switch id {
	case "com.google.chrome", "com.microsoft.edgemac", "org.mozilla.firefox", "com.brave.browser",
		"firefox", "firefox-esr", "org.mozilla.firefox.desktop", "google-chrome", "chrome", "chromium",
		"chromium-browser", "org.chromium.chromium", "com.google.chrome.desktop", "msedge", "microsoft-edge",
		"brave", "brave-browser", "com.brave.browser.desktop", "org.gnome.epiphany", "vivaldi", "opera":
		return true
	}
	return strings.HasPrefix(id, "com.apple.safari") || containsAny(name, "firefox", "chromium", "google chrome", "microsoft edge", "brave")
}

func isFileManager(id, name string) bool {
	switch id {
	case "com.apple.finder", "org.gnome.nautilus", "nautilus", "dolphin", "org.kde.dolphin", "thunar",
		"nemo", "pcmanfm", "caja", "explorer":
		return true
	}
	return false
}

func isJetBrains(id, name string) bool {
	return strings.Contains(id, "jetbrains") || containsAny(name, "android studio", "intellij", "pycharm", "webstorm", "goland", "clion", "rider")
}

func isElectronLike(id, name string) bool {
	markers := []string{"slack", "discord", "notion", "flue", "wechat", "wework", "feishu", "lark", "codebuddy", "teams", "obsidian", "spotify"}
	for _, m := range markers {
		if strings.Contains(id, m) || strings.Contains(name, m) {
			return true
		}
	}
	return false
}
