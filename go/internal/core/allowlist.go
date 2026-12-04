package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

type AllowlistMode string

const (
	AllowAll      AllowlistMode = "allowAll"
	AllowlistOnly AllowlistMode = "allowlistOnly"
)

// AllowlistConfig matches the Swift JSON shape. On Linux and Windows the
// "bundle IDs" are the app IDs reported by list_apps (desktop IDs or executable names).
type AllowlistConfig struct {
	AllowedBundleIDs []string      `json:"allowedBundleIDs"`
	DeniedBundleIDs  []string      `json:"deniedBundleIDs"`
	Mode             AllowlistMode `json:"mode"`
}

var (
	allowMu  sync.Mutex
	allowCfg = AllowlistConfig{AllowedBundleIDs: []string{}, DeniedBundleIDs: []string{}, Mode: AllowAll}
)

func AllowlistPath() string { return filepath.Join(ConfigDir(), "allowlist.json") }

// LoadAllowlist reads the persisted allowlist if it exists.
func LoadAllowlist() {
	data, err := os.ReadFile(AllowlistPath())
	if err != nil {
		return
	}
	var cfg AllowlistConfig
	if json.Unmarshal(data, &cfg) == nil {
		SetAllowlist(cfg)
	}
}

func CurrentAllowlist() AllowlistConfig {
	allowMu.Lock()
	defer allowMu.Unlock()
	return allowCfg
}

func SetAllowlist(cfg AllowlistConfig) {
	if cfg.Mode == "" {
		cfg.Mode = AllowAll
	}
	cfg.AllowedBundleIDs = uniqueSorted(cfg.AllowedBundleIDs)
	cfg.DeniedBundleIDs = uniqueSorted(cfg.DeniedBundleIDs)
	allowMu.Lock()
	allowCfg = cfg
	allowMu.Unlock()
}

func SaveAllowlist(cfg AllowlistConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(AllowlistPath(), data)
}

// CheckAllowed returns an error if the app may not be targeted.
func CheckAllowed(app AppInfo) error {
	cfg := CurrentAllowlist()
	name := app.Name()
	if app.BundleIdentifier != nil {
		id := *app.BundleIdentifier
		if contains(cfg.DeniedBundleIDs, id) {
			return Errf("%s (%s) is explicitly denied.", name, id)
		}
		if cfg.Mode == AllowlistOnly && !contains(cfg.AllowedBundleIDs, id) {
			return Errf("%s (%s) is not in the allowlist.", name, id)
		}
		return nil
	}
	if cfg.Mode == AllowlistOnly {
		return Errf("%s has no bundle identifier and cannot be verified against the allowlist.", name)
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func uniqueSorted(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range list {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
