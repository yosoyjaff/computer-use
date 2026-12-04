package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ResolveApp matches an identifier (name, app ID or PID string) against the
// running apps, using the same scoring as the Swift AppResolver.
func ResolveApp(identifier string, apps []AppInfo) (AppInfo, error) {
	trimmed := strings.TrimSpace(identifier)
	if trimmed == "" {
		return AppInfo{}, ErrInvalidArgument("App identifier must not be empty.")
	}
	if pid, err := strconv.ParseInt(trimmed, 10, 32); err == nil {
		for _, a := range apps {
			if a.PID == int32(pid) {
				return a, nil
			}
		}
	}
	for _, a := range apps {
		if a.BundleIdentifier != nil && *a.BundleIdentifier == trimmed {
			return a, nil
		}
	}

	lowered := strings.ToLower(trimmed)
	type scored struct {
		app         AppInfo
		match, pref int
	}
	var candidates []scored
	for _, a := range apps {
		if m, ok := matchScore(a, trimmed, lowered); ok {
			candidates = append(candidates, scored{a, m, preferenceScore(a)})
		}
	}
	if len(candidates) == 0 {
		return AppInfo{}, ErrInvalidArgument(fmt.Sprintf("appNotFound(%q)", trimmed))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		l, r := candidates[i], candidates[j]
		if l.match != r.match {
			return l.match > r.match
		}
		if l.pref != r.pref {
			return l.pref > r.pref
		}
		return l.app.PID > r.app.PID
	})
	return candidates[0].app, nil
}

func matchScore(a AppInfo, identifier, lowered string) (int, bool) {
	name := ""
	if a.LocalizedName != nil {
		name = *a.LocalizedName
	}
	nameLowered := strings.ToLower(name)
	bundle := ""
	if a.BundleIdentifier != nil {
		bundle = *a.BundleIdentifier
	}
	bundleLowered := strings.ToLower(bundle)
	leaf := bundle
	if i := strings.LastIndex(bundle, "."); i >= 0 {
		leaf = bundle[i+1:]
	}
	leafLowered := strings.ToLower(leaf)

	switch {
	case name == identifier:
		return 980, true
	case nameLowered == lowered:
		return 970, true
	case bundleLowered == lowered:
		return 960, true
	case leafLowered == lowered:
		return 950, true
	case strings.Contains(leafLowered, lowered):
		return 930, true
	case strings.Contains(bundleLowered, lowered):
		return 920, true
	case strings.HasPrefix(nameLowered, lowered):
		return 900, true
	case strings.Contains(nameLowered, lowered):
		return 820, true
	case strings.HasPrefix(leafLowered, lowered):
		return 810, true
	}
	return 0, false
}

func preferenceScore(a AppInfo) int {
	score := 0
	switch a.ActivationPolicy {
	case "regular":
		score += 300
	case "accessory":
		score += 150
	}
	if a.IsActive {
		score += 40
	}
	if !a.IsHidden {
		score += 10
	}
	if a.IsFinishedLaunching {
		score += 5
	}
	text := strings.ToLower(a.Name())
	if a.BundleIdentifier != nil {
		text += " " + strings.ToLower(*a.BundleIdentifier)
	}
	for _, marker := range []string{" helper", ".helper", "webcontent", "networking", "graphics and media", ".gpu", "renderer", "plugin", "platformsupport"} {
		if strings.Contains(text, marker) {
			score -= 120
			break
		}
	}
	return score
}
