//go:build linux

// Package backend selects the platform implementation at build time.
package backend

import (
	"github.com/yosoyjaff/computer-use/go/internal/platform"
	"github.com/yosoyjaff/computer-use/go/internal/platform/linux"
)

func New() (platform.Backend, error) { return linux.New() }
