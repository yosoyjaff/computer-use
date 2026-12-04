// Command computer-use is the MCP stdio server for Linux and Windows.
// On macOS use the Swift server (swift build) at the repository root.
package main

import (
	"fmt"
	"os"

	"github.com/yosoyjaff/computer-use/go/internal/backend"
	"github.com/yosoyjaff/computer-use/go/internal/core"
	"github.com/yosoyjaff/computer-use/go/internal/mcp"
	"github.com/yosoyjaff/computer-use/go/internal/tools"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println("computer-use", core.Version)
		return
	}
	b, err := backend.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "computer-use:", err)
		os.Exit(1)
	}
	core.LoadAllowlist()
	h := tools.NewHandler(b)
	err = mcp.NewServer(os.Stdin, os.Stdout, h).Run()
	h.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, "computer-use mcp fatal error:", err)
		os.Exit(1)
	}
}
