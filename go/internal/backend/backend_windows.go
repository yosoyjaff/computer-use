//go:build windows

// Package backend selects the platform implementation at build time.
package backend

import (
	"github.com/yosoyjaff/computer-use/go/internal/platform"
	"github.com/yosoyjaff/computer-use/go/internal/platform/windows"
)

func New() (platform.Backend, error) { return windows.New() }
