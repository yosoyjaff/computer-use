package core

import (
	"fmt"
	"strconv"
	"strings"
)

// Error messages mirror ComputerUseCoreError in the Swift server so that the
// Codex-style error mapping produces the same strings on every platform.

type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func Errf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

func ErrInvalidArgument(msg string) error { return &Error{Msg: msg} }

func ErrProcessNotFound(pid int32) error {
	return Errf("Could not find a running app for PID=%d.", pid)
}

func ErrWindowNotFound(pid int32, windowID *uint32) error {
	if windowID != nil {
		return Errf("Could not find windowID=%d for PID=%d.", *windowID, pid)
	}
	return Errf("Could not find a captureable window for PID=%d.", pid)
}

func ErrUIElementNotFound(pid int32, windowIndex int, path []int) error {
	rendered := "(root)"
	if len(path) > 0 {
		rendered = JoinInts(path)
	}
	return Errf("Could not resolve a UI element for PID=%d at windowIndex=%d, path=%s.", pid, windowIndex, rendered)
}

var ErrMissingAccessibility = &Error{Msg: "Accessibility permission is required before Computer Use can inject input."}

var ErrMissingScreenRecording = &Error{Msg: "Screen Recording permission is required before Computer Use can capture window images."}

func ErrStaleSnapshot(appName string) error {
	return &Error{Msg: StaleWarning(appName)}
}

func ErrUnsupported(feature string) error {
	return Errf("%s is not available on this platform.", feature)
}

func JoinInts(values []int) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ",")
}

// MapErrorToCodexStyle converts an error into the string the Codex CUA client expects.
func MapErrorToCodexStyle(err error) string {
	message := err.Error()
	switch {
	case strings.Contains(message, "windowNotFound") || strings.Contains(message, "no captureable window") || strings.Contains(message, "Could not find"):
		return "Apple event error -10005: noWindowsAvailable"
	case strings.Contains(message, "timeout") || strings.Contains(message, "Timeout"):
		return "Apple event error -10005: timeoutReached"
	case strings.Contains(message, "frame") && (strings.Contains(message, "not expose") || strings.Contains(message, "nil")):
		return "Apple event error -10005: elementHasNoFrame"
	case strings.Contains(message, "appNotFound") || strings.Contains(message, "No running app"):
		return fmt.Sprintf("appNotFound(%q)", extractQuoted(message))
	case strings.Contains(message, "Re-query the latest state"):
		return message
	case strings.Contains(message, "notImplemented") || strings.Contains(message, "AXError"):
		return "Accessibility error: AXError.notImplemented"
	}
	return message
}

func extractQuoted(message string) string {
	start := strings.Index(message, "\"")
	if start < 0 {
		return "unknown"
	}
	end := strings.Index(message[start+1:], "\"")
	if end < 0 {
		return "unknown"
	}
	return message[start+1 : start+1+end]
}
