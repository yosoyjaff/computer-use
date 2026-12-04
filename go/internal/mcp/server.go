package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// ToolHandler executes tools/call. It returns the MCP result object or an error,
// which is reported Codex-style as an isError result.
type ToolHandler interface {
	Tools() []json.RawMessage
	Call(name string, args map[string]any) (map[string]any, error)
}

type Server struct {
	t       *Transport
	tools   ToolHandler
	logPath string
}

func NewServer(r io.Reader, w io.Writer, tools ToolHandler) *Server {
	s := &Server{t: NewTransport(r, w), tools: tools}
	if os.Getenv("COMPUTER_USE_MCP_DEBUG") == "1" {
		s.logPath = os.TempDir() + string(os.PathSeparator) + "computer-use-mcp-handshake.log"
	}
	return s
}

func (s *Server) log(format string, args ...any) {
	if s.logPath == "" {
		return
	}
	f, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] [pid=%d] %s\n", time.Now().UTC().Format(time.RFC3339), os.Getpid(), fmt.Sprintf(format, args...))
}

// Run serves requests until stdin closes.
func (s *Server) Run() error {
	s.log("process started, args=%v", os.Args)
	for {
		body, err := s.t.Read()
		if err == io.EOF {
			s.log("run loop exited normally (stdin closed)")
			return nil
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(body)) == 0 {
			continue
		}
		var req map[string]any
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&req); err != nil {
			s.log("invalid JSON: %v", err)
			continue
		}
		method, _ := req["method"].(string)
		s.log("dispatch method=%s id=%v", method, req["id"])
		resp := s.handle(req)
		if resp == nil {
			continue
		}
		out, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		if err := s.t.Write(out); err != nil {
			return err
		}
	}
}

func (s *Server) handle(req map[string]any) map[string]any {
	method, _ := req["method"].(string)
	id, hasID := req["id"]
	params, _ := req["params"].(map[string]any)

	result := func(r any) map[string]any {
		if !hasID || id == nil {
			return nil
		}
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": r}
	}

	switch method {
	case "initialize":
		version := "2025-03-26"
		if v, ok := params["protocolVersion"].(string); ok {
			version = v
		}
		return result(map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "computer-use", "version": core.Version},
		})
	case "ping":
		return result(map[string]any{})
	case "tools/list":
		return result(map[string]any{"tools": s.tools.Tools()})
	case "tools/call":
		if !hasID {
			return nil
		}
		name, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		if name == "" {
			return result(errorResult(core.ErrInvalidArgument("Missing tool name.")))
		}
		r, err := s.safeCall(name, args)
		if err != nil {
			return result(errorResult(err))
		}
		return result(r)
	}
	if strings.HasPrefix(method, "notifications/") || !hasID {
		return nil
	}
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": -32601, "message": "Method not found: " + method},
	}
}

// safeCall turns panics in platform code into tool errors instead of killing the server.
func (s *Server) safeCall(name string, args map[string]any) (r map[string]any, err error) {
	defer func() {
		if p := recover(); p != nil {
			s.log("panic in %s: %v", name, p)
			err = core.Errf("Internal error in %s: %v", name, p)
		}
	}()
	return s.tools.Call(name, args)
}

func errorResult(err error) map[string]any {
	msg := core.MapErrorToCodexStyle(err)
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": msg}},
		"isError":           true,
		"structuredContent": map[string]any{"error": msg},
	}
}
