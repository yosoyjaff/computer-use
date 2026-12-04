//go:build linux

package linux

import (
	"strings"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

var namedKeysyms = map[string]uint32{
	"Up": 0xff52, "Down": 0xff54, "Left": 0xff51, "Right": 0xff53,
	"Page_Up": 0xff55, "Page_Down": 0xff56, "Home": 0xff50, "End": 0xff57,
	"Return": 0xff0d, "Tab": 0xff09, "space": 0x20, "BackSpace": 0xff08,
	"Delete": 0xffff, "Escape": 0xff1b, "Insert": 0xff63, "Menu": 0xff67,
	"Print": 0xff61, "Caps_Lock": 0xffe5,
}

var modifierKeysyms = map[string]uint32{
	"shift": 0xffe1, // Shift_L
	"ctrl":  0xffe3, // Control_L
	"alt":   0xffe9, // Alt_L
	"super": 0xffeb, // Super_L
}

// keysymFor maps a canonical key name or a single character to an X keysym.
func keysymFor(key string) (uint32, bool) {
	if v, ok := namedKeysyms[key]; ok {
		return v, true
	}
	if strings.HasPrefix(key, "F") && len(key) > 1 {
		n := 0
		for _, c := range key[1:] {
			if c < '0' || c > '9' {
				n = -1
				break
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= 24 {
			return 0xffbe + uint32(n-1), true
		}
	}
	r := []rune(key)
	if len(r) == 1 {
		return runeKeysym(r[0]), true
	}
	return 0, false
}

// runeKeysym follows the X11 rule: Latin-1 maps directly, everything else is 0x01000000+codepoint.
func runeKeysym(r rune) uint32 {
	switch r {
	case '\n', '\r':
		return 0xff0d
	case '\t':
		return 0xff09
	case '\b':
		return 0xff08
	}
	if (r >= 0x20 && r <= 0x7e) || (r >= 0xa0 && r <= 0xff) {
		return uint32(r)
	}
	return 0x01000000 | uint32(r)
}

// keyChord returns modifier keysyms and the main keysym of a key spec.
func keyChord(k core.KeySpec) ([]uint32, uint32, error) {
	sym, ok := keysymFor(k.Key)
	if !ok {
		return nil, 0, core.Errf("Unknown key: '%s'. See docs for supported key names.", k.Raw)
	}
	mods := make([]uint32, 0, len(k.Modifiers))
	for _, m := range k.Modifiers {
		mods = append(mods, modifierKeysyms[m])
	}
	return mods, sym, nil
}

// evdev button codes used by Mutter and the RemoteDesktop portal.
func evdevButton(b core.MouseButton) int32 {
	switch b {
	case core.ButtonRight:
		return 0x111
	case core.ButtonMiddle:
		return 0x112
	}
	return 0x110
}
