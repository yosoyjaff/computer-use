package core

import (
	"strings"
	"unicode/utf8"
)

// KeySpec is a parsed key combination such as "ctrl+shift+a" or "Return".
type KeySpec struct {
	// Modifiers in canonical form: super, ctrl, alt, shift.
	Modifiers []string
	// Key is the canonical key name (see namedKeys) or a single character.
	Key string
	// Raw is the original key part as the client sent it.
	Raw string
}

// namedKeys maps accepted spellings (lower-cased) to canonical names.
// The canonical names are X11 keysym names, which every backend maps further.
var namedKeys = map[string]string{
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"page_up": "Page_Up", "pageup": "Page_Up", "prior": "Page_Up",
	"page_down": "Page_Down", "pagedown": "Page_Down", "next": "Page_Down",
	"home": "Home", "end": "End",
	"return": "Return", "enter": "Return", "kp_enter": "Return",
	"tab": "Tab", "space": "space",
	"backspace":     "BackSpace",
	"forwarddelete": "Delete",
	"escape":        "Escape", "esc": "Escape",
	"insert": "Insert", "ins": "Insert",
	"menu": "Menu", "apps": "Menu",
	"print": "Print", "printscreen": "Print",
	"capslock": "Caps_Lock", "caps_lock": "Caps_Lock",
	"f1": "F1", "f2": "F2", "f3": "F3", "f4": "F4", "f5": "F5", "f6": "F6",
	"f7": "F7", "f8": "F8", "f9": "F9", "f10": "F10", "f11": "F11", "f12": "F12",
	"f13": "F13", "f14": "F14", "f15": "F15", "f16": "F16", "f17": "F17", "f18": "F18",
	"f19": "F19", "f20": "F20", "f21": "F21", "f22": "F22", "f23": "F23", "f24": "F24",
}

// ParseKeySpec parses specs like "super+f", "ctrl+shift+a", "Up", "Return".
// "delete" means backspace and "Delete" means forward delete, as in the Swift server.
func ParseKeySpec(spec string) (KeySpec, error) {
	rawParts := strings.Split(spec, "+")
	// "ctrl++" means ctrl and the plus key.
	if strings.HasSuffix(spec, "++") {
		rawParts = append(rawParts[:len(rawParts)-2], "+")
	}
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		parts = append(parts, strings.TrimSpace(p))
	}
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return KeySpec{}, ErrInvalidArgument("Key spec must not be empty.")
	}

	var mods []string
	for _, m := range parts[:len(parts)-1] {
		switch strings.ToLower(m) {
		case "super", "cmd", "command", "win", "meta":
			mods = appendUnique(mods, "super")
		case "ctrl", "control":
			mods = appendUnique(mods, "ctrl")
		case "alt", "option":
			mods = appendUnique(mods, "alt")
		case "shift":
			mods = appendUnique(mods, "shift")
		default:
			return KeySpec{}, Errf("Unknown modifier: '%s'. Use super/ctrl/alt/shift.", m)
		}
	}

	keyPart := parts[len(parts)-1]
	key, ok := canonicalKey(keyPart)
	if !ok {
		return KeySpec{}, Errf("Unknown key: '%s'. See docs for supported key names.", keyPart)
	}
	return KeySpec{Modifiers: mods, Key: key, Raw: keyPart}, nil
}

func canonicalKey(name string) (string, bool) {
	if utf8.RuneCountInString(name) == 1 {
		return strings.ToLower(name), true
	}
	switch name {
	case "Delete":
		return "Delete", true
	case "delete", "BackSpace":
		return "BackSpace", true
	}
	if k, ok := namedKeys[strings.ToLower(name)]; ok {
		return k, true
	}
	return "", false
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
