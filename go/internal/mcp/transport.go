// Package mcp implements the stdio JSON-RPC transport of the MCP server.
package mcp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Transport auto-detects the framing from the first message, like the Swift server:
//   - NDJSON: one JSON object per line (Claude Code, MCP SDK 2025-11-25)
//   - Content-Length headers (older MCP clients, Codex)
type Transport struct {
	r      *bufio.Reader
	w      io.Writer
	mu     sync.Mutex
	ndjson *bool
}

func NewTransport(r io.Reader, w io.Writer) *Transport {
	return &Transport{r: bufio.NewReaderSize(r, 1<<20), w: w}
}

// Read returns the next message body, or io.EOF when the input is closed.
func (t *Transport) Read() ([]byte, error) {
	first, err := t.readLine()
	if err != nil {
		return nil, err
	}
	if t.ndjson == nil {
		v := strings.HasPrefix(strings.TrimLeft(first, " \t"), "{")
		t.ndjson = &v
	}
	if *t.ndjson {
		return []byte(first), nil
	}

	contentLength := -1
	line := first
	for {
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "content-length") {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err == nil {
				contentLength = n
			}
		}
		line, err = t.readLine()
		if err != nil {
			return nil, err
		}
	}
	if contentLength < 0 {
		return nil, errors.New("Missing Content-Length header.")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(t.r, body); err != nil {
		return nil, fmt.Errorf("Unexpected EOF while reading JSON-RPC body: %w", err)
	}
	return body, nil
}

// Write sends one message using the detected framing.
func (t *Transport) Write(body []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ndjson != nil && *t.ndjson {
		_, err := t.w.Write(append(body, '\n'))
		return err
	}
	if _, err := fmt.Fprintf(t.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err := t.w.Write(body)
	return err
}

func (t *Transport) readLine() (string, error) {
	line, err := t.r.ReadString('\n')
	if err != nil {
		if err == io.EOF && line != "" {
			return strings.TrimRight(line, "\r\n"), nil
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
