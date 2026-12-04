//go:build !linux && !windows

// Package backend selects the platform implementation at build time.
package backend

import (
	"errors"

	"github.com/yosoyjaff/computer-use/go/internal/platform"
)

func New() (platform.Backend, error) {
	return nil, errors.New("this platform is not supported by the Go server; on macOS build the Swift server with `swift build`")
}
