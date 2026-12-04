package core

import (
	"os"
	"path/filepath"
)

// Version of the Go server. Keep in step with Sources/ComputerUseCore/Version.swift.
// Version is set at release time with -ldflags "-X .../core.Version=X.Y.Z".
var Version = "0.2.0-dev"

// DirName is the folder name used under the user's config and cache dirs.
const DirName = "computer-use"

// ConfigDir is $XDG_CONFIG_HOME/computer-use (~/.config on Linux, %AppData% on Windows).
func ConfigDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, DirName)
}

// CacheDir is $XDG_CACHE_HOME/computer-use (~/.cache on Linux, %LocalAppData% on Windows).
// It is created on demand.
func CacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, DirName)
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// WriteFileAtomic writes data to path via a temp file and rename.
func WriteFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
