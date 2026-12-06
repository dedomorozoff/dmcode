package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dedomorozoff/dmcode/internal/editor/debug"
)

// Diagnostic represents a compiler error, warning, or hint.
type Diagnostic struct {
	Line     int // 0-indexed
	Col      int // 0-indexed
	EndLine  int // 0-indexed
	EndCol   int // 0-indexed
	Severity int // 1: Error, 2: Warning, 3: Info, 4: Hint
	Message  string
	Source   string
}

// Location represents a target location in a file.
type Location struct {
	Path string
	Line int // 0-indexed
	Col  int // 0-indexed
}

// CompletionItem is a single LSP textDocument/completion candidate.
type CompletionItem struct {
	Label  string
	Kind   int
	Detail string
}

// Client is a JSON-RPC 2.0 LSP client over stdin/stdout.
type Client struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	nextID      int64
	rootURI     string
	mu          sync.Mutex
	writeMu     sync.Mutex    // serializes ALL writes + the didOpen transition
	initDone    chan struct{} // closed once the initialize handshake finished
	pending     map[int64]chan json.RawMessage
	opened      map[string]bool
	versions    map[string]int
	diagnostics map[string][]Diagnostic
	diagStamp   map[string]uint64
	diagMu      sync.RWMutex
	onDiag      func(path string, diags []Diagnostic)
}

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      *int64      `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Start launches the language server command (e.g. "gopls") with project root.
func Start(serverCmd string, args []string, rootDir string, onDiag func(path string, diags []Diagnostic)) (*Client, error) {
	cmd := exec.Command(serverCmd, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	rootAbs, _ := filepath.Abs(rootDir)
	rootURI := pathToURI(rootAbs)

	c := &Client{
		cmd:         cmd,
		stdin:       stdin,
		stdout:      stdout,
		rootURI:     rootURI,
		initDone:    make(chan struct{}),
		pending:     make(map[int64]chan json.RawMessage),
		opened:      make(map[string]bool),
		versions:    make(map[string]int),
		diagnostics: make(map[string][]Diagnostic),
		diagStamp:   make(map[string]uint64),
		onDiag:      onDiag,
	}

	go debug.CapturePanicReport(c.readLoop)
	go debug.CapturePanicReport(c.initialize)

	return c, nil
}

func pathToURI(path string) string {
	// Replace backslashes on every host: filepath.ToSlash only does so under
	// Windows, and drive-letter paths must map to file:///C:/... identically
	// regardless of where the editor or a test runs.
	path = strings.ReplaceAll(path, "\\", "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "file://" + (&url.URL{Path: path}).EscapedPath()
}

func uriToPath(uriStr string) string {
	u, err := url.Parse(uriStr)
	if err != nil {
		return uriStr
	}
	path := u.Path
	// On Windows, file:///c:/path -> c:/path
	if len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func (c *Client) initialize() {
	params := map[string]interface{}{
		"processId": nil,
		"rootUri":   c.rootURI,
		"capabilities": map[string]interface{}{
			"textDocument": map[string]interface{}{
				"definition": map[string]interface{}{"dynamicRegistration": false},
				"hover":      map[string]interface{}{"dynamicRegistration": false},
				"formatting": map[string]interface{}{"dynamicRegistration": false},
				"completion": map[string]interface{}{"dynamicRegistration": false},
			},
		},
	}
	_, _ = c.call("initialize", params)
	_ = c.notify("initialized", map[string]interface{}{})
	// Only now may other messages (didOpen/didChange/completion) be written:
	// gopls accepts them only after the initialize handshake, and messages that
	// arrive beforehand make the first completion hang until it times out.
	close(c.initDone)
}

func (c *Client) Close() error {
	_ = c.notify("exit", nil)
	_ = c.stdin.Close()
	_ = c.stdout.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	return nil
}

func (c *Client) readLoop() {
	r := bufio.NewReader(c.stdout)
	for {
		// Read Content-Length header
		contentLength := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				c.closePending()
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				parts := strings.Split(line, ":")
				if len(parts) >= 2 {
					contentLength, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
				}
			}
		}
		if contentLength <= 0 {
			continue
		}
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(r, body); err != nil {
			c.closePending()
			return
		}

		var resp rpcResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			continue
		}

		if resp.ID != nil {
			c.mu.Lock()
			ch, ok := c.pending[*resp.ID]
			delete(c.pending, *resp.ID)
			c.mu.Unlock()
			if ok {
				ch <- resp.Result
			}
		} else if resp.Method != "" {
			c.handleNotification(resp.Method, resp.Params)
		}
	}
}

func (c *Client) handleNotification(method string, params json.RawMessage) {
	if method == "textDocument/publishDiagnostics" {
		var diagParams struct {
			URI         string `json:"uri"`
			Diagnostics []struct {
				Range struct {
					Start struct {
						Line      int `json:"line"`
						Character int `json:"character"`
					} `json:"start"`
					End struct {
						Line      int `json:"line"`
						Character int `json:"character"`
					} `json:"end"`
				} `json:"range"`
				Severity int    `json:"severity"`
				Message  string `json:"message"`
				Source   string `json:"source"`
			} `json:"diagnostics"`
		}
		if err := json.Unmarshal(params, &diagParams); err == nil {
			path := uriToPath(diagParams.URI)
			var diags []Diagnostic
			for _, d := range diagParams.Diagnostics {
				diags = append(diags, Diagnostic{
					Line:     d.Range.Start.Line,
					Col:      d.Range.Start.Character,
					EndLine:  d.Range.End.Line,
					EndCol:   d.Range.End.Character,
					Severity: d.Severity,
					Message:  d.Message,
					Source:   d.Source,
				})
			}
			c.diagMu.Lock()
			c.diagnostics[path] = diags
			c.diagStamp[path]++
			c.diagMu.Unlock()

			if c.onDiag != nil {
				c.onDiag(path, diags)
			}
		}
	}
}

// DiagnosticStamp counts the diagnostic sets the server has published for
// path. It is how "the diagnostics for the content I just opened" is *stated*
// rather than assumed: a caller records the stamp before its didOpen or
// didChange and waits for a different one, so a set published for the previous
// content cannot be mistaken for an answer about the new one.
func (c *Client) DiagnosticStamp(path string) uint64 {
	abs, _ := filepath.Abs(path)
	c.diagMu.RLock()
	defer c.diagMu.RUnlock()
	return c.diagStamp[abs]
}

// WaitDiagnostics waits for the server to publish a new set for path and
// returns the latest one.
//
// The wait is a settle, not a single publish. A server may publish an empty set
// the moment a document opens and the real one after it has type-checked —
// returning the first would report a file with errors as clean, which is the
// one answer a diagnostics call must never give. So every publish that arrives
// restarts a short quiet window, and the set returned is the last one published
// before the window ran out. A caller with a deadline still gets the best
// answer available when it expires, with fresh=false saying it was not settled.
func (c *Client) WaitDiagnostics(ctx context.Context, path string, after uint64, budget, settle time.Duration) ([]Diagnostic, bool) {
	abs, _ := filepath.Abs(path)
	deadline := time.Now().Add(budget)
	quiet := time.Now().Add(settle)
	var last []Diagnostic
	settled := false
	for {
		stamp := c.DiagnosticStamp(abs)
		if stamp != after {
			after = stamp
			last = c.GetDiagnostics(abs)
			quiet = time.Now().Add(settle)
			settled = true
		}
		now := time.Now()
		if now.After(deadline) {
			return last, settled
		}
		if settled && now.After(quiet) {
			return last, true
		}
		wait := 20 * time.Millisecond
		if settled && time.Until(quiet) < wait {
			wait = time.Until(quiet)
		}
		select {
		case <-ctx.Done():
			return last, false
		case <-time.After(wait):
		}
	}
}

func (c *Client) GetDiagnostics(path string) []Diagnostic {
	abs, _ := filepath.Abs(path)
	c.diagMu.RLock()
	defer c.diagMu.RUnlock()
	return c.diagnostics[abs]
}

// callTimeout bounds how long call blocks waiting for a server response. It
// must stay generous: on a cold start gopls indexes the whole module graph
// before it can answer the first completion, which can take close to a minute
// on a slow machine. Calls run off the UI thread, so a long cap costs nothing
// interactively and only turns a genuinely hung server into an error.
const callTimeout = 60 * time.Second

// closePending unblocks every call still waiting for a response. Called from
// the read loop once the server process dies, so callers error out promptly
// instead of draining the full timeout.
func (c *Client) closePending() {
	c.mu.Lock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *Client) call(method string, params interface{}) (json.RawMessage, error) {
	return c.callCtx(context.Background(), method, params)
}

// callCtx is call with a caller's lifetime. The editor's own requests live as
// long as the tab does and use the plain call; the agent's tools run inside a
// turn that can be cancelled and a budget that must hold, so they pass theirs.
func (c *Client) callCtx(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	// All requests must wait for the initialize handshake: gopls processes
	// initialize first and will not answer completion/definition requests that
	// arrive before it. Without this gate the first completion races the init
	// goroutine and times out.
	if method != "initialize" {
		select {
		case <-c.initDone:
		case <-time.After(callTimeout):
			return nil, fmt.Errorf("lsp: %s timed out before initialize", method)
		}
	}
	id := atomic.AddInt64(&c.nextID, 1)
	ch := make(chan json.RawMessage, 1)

	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	c.writeMu.Lock()
	_, err = c.stdin.Write(append([]byte(header), data...))
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	select {
	case res, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("lsp: %s server closed", method)
		}
		return res, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(callTimeout):
		return nil, fmt.Errorf("lsp: %s timed out", method)
	}
}

func (c *Client) notify(method string, params interface{}) error {
	// Notifications are also gated on the initialize handshake. A didOpen
	// written before initialize makes gopls never answer the subsequent
	// completion; DidChange may be issued by any goroutine at any time, so
	// every write path must wait, not just the request path.
	if method != "initialized" && method != "exit" {
		select {
		case <-c.initDone:
		case <-time.After(callTimeout):
			return fmt.Errorf("lsp: %s timed out before initialize", method)
		}
	}
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	c.writeMu.Lock()
	_, err = c.stdin.Write(append([]byte(header), data...))
	c.writeMu.Unlock()
	return err
}

// EnsureOpened sends textDocument/didOpen for path exactly once. The eager
// goroutine in the editor and the lazy request goroutines may race; holding
// writeMu across the "decide to open → written → marked" span guarantees a
// later didChange can never hit the pipe before didOpen, which gopls would
// silently drop and resurface as an empty completion.
func (c *Client) EnsureOpened(path, languageID, text string) error {
	// didOpen must never reach gopls before initialize: it would hang the
	// first completion. Wait for the handshake first, then serialize the write
	// against didChange via writeMu.
	select {
	case <-c.initDone:
	case <-time.After(callTimeout):
		return fmt.Errorf("lsp: didOpen timed out before initialize")
	}
	abs, _ := filepath.Abs(path)
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.opened[abs] {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri":        pathToURI(abs),
			"languageId": languageID,
			"version":    1,
			"text":       text,
		},
	}
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  "textDocument/didOpen",
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	_, err = c.stdin.Write(append([]byte(header), data...))
	if err == nil {
		c.mu.Lock()
		c.opened[abs] = true
		c.mu.Unlock()
	}
	return err
}

// DidOpen informs the server that a document was opened.
func (c *Client) DidOpen(path, languageID, text string) {
	_ = c.EnsureOpened(path, languageID, text)
}

// DidChange informs the server that a document was edited. Versions bump
// monotonically per document; gopls ignores changes that do not follow the
// last version it saw, and the editor fires these from many goroutines.
func (c *Client) DidChange(path, text string, _ int) {
	abs, _ := filepath.Abs(path)
	c.mu.Lock()
	c.versions[abs]++
	v := c.versions[abs]
	c.mu.Unlock()
	_ = c.notify("textDocument/didChange", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri":     pathToURI(abs),
			"version": v,
		},
		"contentChanges": []map[string]interface{}{
			{"text": text},
		},
	})
}

// Completion requests textDocument/completion at the given position.
// Returns an empty (non-nil) slice when the server has no suggestions.
func (c *Client) Completion(path string, line, col int) ([]CompletionItem, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/completion", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"context": map[string]interface{}{"triggerKind": 1}, // Invoked
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}

	// Result is either []CompletionItem or {isIncomplete, items:[...]}.
	var items []CompletionItem
	if err := json.Unmarshal(res, &items); err == nil && items != nil {
		return items, nil
	}
	var wrap struct {
		Items []CompletionItem `json:"items"`
	}
	if err := json.Unmarshal(res, &wrap); err == nil {
		return wrap.Items, nil
	}
	return nil, nil
}

// Definition requests the jump target for Go to Definition.
//
// The context is the caller's lifetime, like References: the editor jumps on a
// tab that lives as long as the program and passes a background one, while the
// agent's tool runs inside a turn with a budget and passes that.
func (c *Client) Definition(ctx context.Context, path string, line, col int) (*Location, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.callCtx(ctx, "textDocument/definition", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}

	// Definition can return Location or []Location
	var loc struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &loc); err == nil && loc.URI != "" {
		return &Location{
			Path: uriToPath(loc.URI),
			Line: loc.Range.Start.Line,
			Col:  loc.Range.Start.Character,
		}, nil
	}

	var locs []struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &locs); err == nil && len(locs) > 0 {
		return &Location{
			Path: uriToPath(locs[0].URI),
			Line: locs[0].Range.Start.Line,
			Col:  locs[0].Range.Start.Character,
		}, nil
	}

	return nil, nil
}

// References asks where a symbol at a position is used. includeDecl includes
// the declaration itself, which the agent's tool sets to false by default: a
// definition is where the symbol is, a reference is who else names it, and a
// list that mixes them reads as "twenty places" for a symbol used once.
//
// The protocol answers either a list of locations or null; a null result is an
// empty list and not an error, because "nothing else uses this" is a real and
// useful answer.
func (c *Client) References(ctx context.Context, path string, line, col int, includeDecl bool) ([]Location, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.callCtx(ctx, "textDocument/references", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"context": map[string]interface{}{
			"includeDeclaration": includeDecl,
		},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	var raw []struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	out := make([]Location, 0, len(raw))
	for _, r := range raw {
		out = append(out, Location{
			Path: uriToPath(r.URI),
			Line: r.Range.Start.Line,
			Col:  r.Range.Start.Character,
		})
	}
	return out, nil
}
