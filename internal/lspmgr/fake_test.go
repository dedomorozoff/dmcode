package lspmgr

// A fake language server, re-executed as this test binary.
//
// The manager has to be tested without gopls: gopls is slow, it is not
// installed everywhere, and its answers are about a real module graph — three
// properties that make a test which depends on it either slow, skipped or
// about gopls. The re-executed binary speaks the same JSON-RPC over the same
// pipes, so everything between `lsp.Start` and a diagnostic line is real.
//
// The fake is deliberately awkward in one way: for a document containing TWO it
// publishes an empty set first and the real one 120 ms later. That is what a
// server does while it type-checks, and returning the first publish would report
// the file as clean — the one answer a diagnostics call must never give.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dedomorozoff/dmcode/internal/editor/lsp"
)

func serveFake() {
	silent := os.Getenv("DMCODE_FAKE_LSP_SILENT") == "1"
	in := bufio.NewReader(os.Stdin)
	out := os.Stdout
	for {
		body, err := readFrame(in)
		if err != nil {
			return
		}
		var msg struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      *int64          `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			reply(out, msg.ID, map[string]any{"capabilities": map[string]any{
				"textDocumentSync":   1,
				"definitionProvider": true,
				"referencesProvider": true,
			}})
		case "shutdown":
			reply(out, msg.ID, nil)
		case "exit":
			return
		case "textDocument/didOpen", "textDocument/didChange":
			if silent {
				// A server that is still indexing: it took the document and said
				// nothing. That is the shape a diagnostics tool must not read as
				// "clean".
				continue
			}
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
					// didOpen carries text here; didChange carries it in
					// contentChanges, and the fake only needs the text.
					Text string `json:"text"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			text := p.TextDocument.Text
			if len(p.ContentChanges) > 0 {
				text = p.ContentChanges[0].Text
			}
			uri := p.TextDocument.URI
			if strings.Contains(text, "TWO") {
				notify(out, "textDocument/publishDiagnostics", map[string]any{
					"uri": uri, "diagnostics": []any{},
				})
				go func(u string) {
					time.Sleep(120 * time.Millisecond)
					notify(out, "textDocument/publishDiagnostics", map[string]any{
						"uri": u, "diagnostics": fakeDiags(text),
					})
				}(uri)
				continue
			}
			notify(out, "textDocument/publishDiagnostics", map[string]any{
				"uri": uri, "diagnostics": fakeDiags(text),
			})
		case "textDocument/definition":
			reply(out, msg.ID, map[string]any{
				"uri": fileURI(msg.Params),
				"range": map[string]any{
					"start": map[string]any{"line": 4, "character": 5},
					"end":   map[string]any{"line": 4, "character": 9},
				},
			})
		case "textDocument/references":
			uri := fileURI(msg.Params)
			reply(out, msg.ID, []any{
				map[string]any{"uri": uri, "range": map[string]any{"start": map[string]any{"line": 2, "character": 1}}},
				map[string]any{"uri": uri, "range": map[string]any{"start": map[string]any{"line": 7, "character": 3}}},
			})
		}
	}
}

func fileURI(params json.RawMessage) string {
	var p struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	_ = json.Unmarshal(params, &p)
	return p.TextDocument.URI
}

// fakeDiags reports one error per line containing BROKEN, at column 0.
func fakeDiags(text string) []any {
	var out []any
	for i, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "BROKEN") {
			continue
		}
		out = append(out, map[string]any{
			"range": map[string]any{
				"start": map[string]any{"line": i, "character": 0},
				"end":   map[string]any{"line": i, "character": 6},
			},
			"severity": 1,
			"message":  "this line is broken",
			"source":   "fake",
		})
	}
	return out
}

func readFrame(in *bufio.Reader) ([]byte, error) {
	length := 0
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(strings.ToLower(line), "content-length:"); ok {
			length, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if length == 0 {
		return nil, fmt.Errorf("no content length")
	}
	buf := make([]byte, length)
	if _, err := in.Read(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func reply(out *os.File, id *int64, result any) {
	if id == nil {
		return
	}
	writeFrame(out, map[string]any{"jsonrpc": "2.0", "id": *id, "result": result})
}

func notify(out *os.File, method string, params any) {
	writeFrame(out, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func writeFrame(out *os.File, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintf(out, "Content-Length: %d\r\n\r\n", len(data))
	_, _ = out.Write(data)
}

// loc is a tiny helper for the assertions: a location as the manager sees it.
func loc(path string, line, col int) lsp.Location {
	return lsp.Location{Path: path, Line: line, Col: col}
}
