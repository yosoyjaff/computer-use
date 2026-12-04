package tools

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// Argument helpers. Messages match the Swift server.

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case bool:
		// Swift's NSNumber bridges booleans too.
		if n {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func optDouble(args map[string]any, key string) *float64 {
	if v, ok := number(args[key]); ok {
		return &v
	}
	return nil
}

func optInt(args map[string]any, key string) *int {
	if v, ok := number(args[key]); ok {
		i := int(math.Trunc(v))
		return &i
	}
	return nil
}

// optIntCoerced also accepts numeric strings (Codex sends element_index as a string).
func optIntCoerced(args map[string]any, key string) *int {
	if i := optInt(args, key); i != nil {
		return i
	}
	if s, ok := args[key].(string); ok {
		if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return &i
		}
	}
	return nil
}

func reqInt32(args map[string]any, key string) (int32, error) {
	v, ok := number(args[key])
	if !ok {
		return 0, core.Errf("Expected numeric '%s'.", key)
	}
	return int32(v), nil
}

func reqInt(args map[string]any, key string) (int, error) {
	v, ok := number(args[key])
	if !ok {
		return 0, core.Errf("Expected integer '%s'.", key)
	}
	return int(v), nil
}

func reqDouble(args map[string]any, keys ...string) (float64, error) {
	for _, k := range keys {
		if v, ok := number(args[k]); ok {
			return v, nil
		}
	}
	return 0, core.Errf("Expected numeric '%s'.", strings.Join(keys, "' or '"))
}

func optString(args map[string]any, key string) *string {
	if s, ok := args[key].(string); ok {
		return &s
	}
	return nil
}

func reqString(args map[string]any, key string) (string, error) {
	if s, ok := args[key].(string); ok {
		return s, nil
	}
	return "", core.Errf("Expected string '%s'.", key)
}

func optBool(args map[string]any, key string) *bool {
	switch v := args[key].(type) {
	case bool:
		return &v
	case json.Number:
		f, err := v.Float64()
		if err == nil {
			b := f != 0
			return &b
		}
	}
	return nil
}

func optIntArray(args map[string]any, key string) ([]int, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, core.Errf("Expected integer array '%s'.", key)
	}
	out := make([]int, 0, len(list))
	for _, item := range list {
		v, ok := number(item)
		if !ok {
			return nil, core.Errf("Expected integer array '%s'.", key)
		}
		out = append(out, int(v))
	}
	return out, nil
}

func optStringArray(args map[string]any, key string) ([]string, bool) {
	list, ok := args[key].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

func reqValue(args map[string]any, key string) (core.Value, error) {
	raw, ok := args[key]
	if !ok {
		return core.Value{}, core.Errf("Missing '%s'.", key)
	}
	switch v := raw.(type) {
	case string:
		return core.Value{Kind: "string", String: v}, nil
	case bool:
		return core.Value{Kind: "bool", Bool: v}, nil
	}
	if n, ok := number(raw); ok {
		return core.Value{Kind: "number", Number: n}, nil
	}
	return core.Value{}, core.Errf("Expected '%s' to be a string, number, or boolean.", key)
}

func optMouseButton(args map[string]any) (core.MouseButton, error) {
	s := optString(args, "mouse_button")
	if s == nil {
		return core.ButtonLeft, nil
	}
	switch b := core.MouseButton(strings.ToLower(*s)); b {
	case core.ButtonLeft, core.ButtonRight, core.ButtonMiddle:
		return b, nil
	}
	return "", core.ErrInvalidArgument("mouse_button must be one of left, right, or middle.")
}

func optDelivery(args map[string]any) (core.Delivery, error) {
	s := optString(args, "delivery")
	if s == nil {
		return core.DeliveryBackground, nil
	}
	switch d := core.Delivery(*s); d {
	case core.DeliveryBackground, core.DeliveryDirect:
		return d, nil
	}
	return "", core.ErrInvalidArgument("delivery must be 'background' or 'direct'.")
}

func optStrategy(args map[string]any) (core.TextStrategy, error) {
	s := optString(args, "strategy")
	if s == nil {
		return core.TextAuto, nil
	}
	switch st := core.TextStrategy(*s); st {
	case core.TextAuto, core.TextUnicodeEvent, core.TextPasteboard:
		return st, nil
	}
	return "", core.ErrInvalidArgument("strategy must be 'auto', 'unicodeEvent', or 'pasteboard'.")
}

func reqDirection(args map[string]any) (core.ScrollDirection, error) {
	s, err := reqString(args, "direction")
	if err != nil {
		return "", err
	}
	switch d := core.ScrollDirection(strings.ToLower(s)); d {
	case core.ScrollUp, core.ScrollDown, core.ScrollLeft, core.ScrollRight:
		return d, nil
	}
	return "", core.ErrInvalidArgument("Expected scroll direction 'direction' to be one of up, down, left, or right.")
}
