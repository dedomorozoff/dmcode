package lspmgr

// lspmgr is the agent's side of the language servers: which server speaks for a
// file, one process per (language, workspace), started on first use and shut
// down when it has not been asked anything for a while.
//
// It exists as its own package because the editor already has a client
// (internal/editor/lsp) and that client is not an agent tool: it is one tab's
// connection, rooted where the editor is, with no notion of a second language
// or of a memory budget. Wrapping it here rather than teaching it about servers
// keeps the editor's path — which is tested and works — untouched.
//
// Three decisions are the ones to keep:
//
//   - **A server is started by a question, never by a write.** `Warm` refuses
//     to start anything: a write that suddenly spends four seconds loading a
//     module graph is a write that froze the turn. The tools that exist to ask
//     a server do start one, because starting it is what the model asked for.
//   - **Servers are counted, not trusted.** gopls on a large module is hundreds
//     of megabytes, so the manager keeps at most `maxServers` alive and closes
//     the least recently used one when another is needed. A workspace with Go,
//     TypeScript and Python does not get three servers by accident.
//   - **A file is synced, not opened.** The editor opens a document once and
//     sends changes; the agent reads the file from disk every time, because the
//     turn may have written it a moment ago. Sending a stale document to the
//     server would produce diagnostics for content that is no longer there.

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dedomorozoff/dmcode/internal/editor/lsp"
)

// Server is how to start a language server for one language.
type Server struct {
	// Language is the LSP language id (what a didOpen carries).
	Language string
	// Command is the executable.
	Command string
	// Args are its arguments; "--stdio" for the servers that need telling.
	Args []string
}

// languages maps a file extension to the server that speaks for it.
//
// The list is deliberately short and honest: each entry is a server a user can
// install from its own documentation, and a file whose extension is not here
// gets "no language server for this file" rather than a guess at a binary that
// will not be there.
var languages = map[string]Server{
	".go":  {Language: "go", Command: "gopls"},
	".ts":  {Language: "typescript", Command: "typescript-language-server", Args: []string{"--stdio"}},
	".tsx": {Language: "typescriptreact", Command: "typescript-language-server", Args: []string{"--stdio"}},
	".js":  {Language: "javascript", Command: "typescript-language-server", Args: []string{"--stdio"}},
	".jsx": {Language: "javascriptreact", Command: "typescript-language-server", Args: []string{"--stdio"}},
	".py":  {Language: "python", Command: "pyright-langserver", Args: []string{"--stdio"}},
	".rs":  {Language: "rust", Command: "rust-analyzer"},
	".c":   {Language: "c", Command: "clangd"},
	".h":   {Language: "c", Command: "clangd"},
	".cc":  {Language: "cpp", Command: "clangd"},
	".cpp": {Language: "cpp", Command: "clangd"},
	".hpp": {Language: "cpp", Command: "clangd"},
}

// Supported lists the extensions that have a server, sorted, for a message that
// tells the model what it could ask about instead of naming one file's luck.
func Supported() []string {
	out := make([]string, 0, len(languages))
	for ext := range languages {
		out = append(out, ext)
	}
	sort.Strings(out)
	return out
}

// register adds a language for a test. The table is written once at startup in
// production; a test needs an entry whose command is the test binary, and
// threading that through an option would be a production API that exists for
// one caller.
func register(ext string, s Server) {
	languages[ext] = s
}

// ServerFor answers which server speaks for path.
func ServerFor(path string) (Server, bool) {
	s, ok := languages[strings.ToLower(filepath.Ext(path))]
	return s, ok
}

// ErrNoServer is returned for a file no configured server speaks for.
var ErrNoServer = errors.New("no language server is configured for this file")

// maxServers bounds how many language server processes run at once.
//
// The default is small on purpose: two servers cover "this repo has a backend
// and a frontend", and three gopls-sized processes are a gigabyte of memory
// nobody asked for. DMCODE_LSP_MAX raises or lowers it.
var maxServers = func() int {
	if v := strings.TrimSpace(os.Getenv("DMCODE_LSP_MAX")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 2
}()

// state is one running server.
type state struct {
	client *lsp.Client
	server Server
	used   time.Time
	// content is the hash of the text last sent for each open document, so a
	// second question about the same file does not re-open it and a question
	// after a write does not get the previous text's diagnostics.
	content map[string]string
}

var (
	mu      sync.Mutex
	root    string
	running = map[string]*state{} // key: language + "\x00" + root
	// budget overrides maxServers for a test, and 0 means the package default.
	budget int
)

// SetRoot points the manager at a workspace. Servers started for another root
// are closed: their answers would be about a tree the agent no longer works in,
// which is the same lie a stale git sidebar tells.
func SetRoot(dir string) {
	abs, _ := filepath.Abs(dir)
	mu.Lock()
	if root == abs {
		mu.Unlock()
		return
	}
	root = abs
	old := running
	running = map[string]*state{}
	mu.Unlock()
	for _, s := range old {
		_ = s.client.Close()
	}
}

// Root is the workspace the manager answers about.
func Root() string {
	mu.Lock()
	defer mu.Unlock()
	return root
}

// CloseAll shuts every server down. The editor does not need it — its client
// dies with the tab — but a process that is about to exit should not leave a
// language server behind holding a module graph in memory.
func CloseAll() {
	mu.Lock()
	old := running
	running = map[string]*state{}
	mu.Unlock()
	for _, s := range old {
		_ = s.client.Close()
	}
}

// ForTest bounds the number of servers, so a test can force an eviction
// without starting three real ones.
func ForTest(n int) {
	mu.Lock()
	budget = n
	mu.Unlock()
}

func limit() int {
	if budget > 0 {
		return budget
	}
	return maxServers
}

func rootFor(path string) string {
	if root != "" {
		return root
	}
	abs, _ := filepath.Abs(filepath.Dir(path))
	return abs
}

// client returns a running server for path, starting one if none is alive.
func client(path string) (*state, error) {
	srv, ok := ServerFor(path)
	if !ok {
		return nil, fmt.Errorf("%w (it knows %s)", ErrNoServer, strings.Join(Supported(), " "))
	}
	mu.Lock()
	defer mu.Unlock()
	dir := rootFor(path)
	key := srv.Language + "\x00" + dir
	if s, ok := running[key]; ok {
		s.used = time.Now()
		return s, nil
	}
	if err := makeRoom(); err != nil {
		return nil, err
	}
	c, err := lsp.Start(srv.Command, srv.Args, dir, nil)
	if err != nil {
		return nil, fmt.Errorf("could not start %s: %w", srv.Command, err)
	}
	s := &state{client: c, server: srv, used: time.Now(), content: map[string]string{}}
	running[key] = s
	return s, nil
}

// makeRoom closes the least recently used server until another one fits. The
// caller holds mu.
//
// It closes a server even if it was used a moment ago: the cap is memory, and
// the alternative is refusing to answer while three servers hold module graphs
// the turn does not need. A question in flight on the closed server fails with
// "server closed", which is a worse answer for that one call and a better one
// for everything after it.
func makeRoom() error {
	for len(running) >= limit() {
		var lruKey string
		var lru time.Time
		for k, s := range running {
			if lruKey == "" || s.used.Before(lru) {
				lruKey, lru = k, s.used
			}
		}
		if lruKey == "" {
			break
		}
		_ = running[lruKey].client.Close()
		delete(running, lruKey)
	}
	return nil
}

// syncDoc brings the server's copy of path up to what is on disk and reports
// whether anything was sent. The caller holds nothing; the state's own content
// map is only read and written from one tool call at a time in practice, and a
// second caller that raced it would resend the same text — which a server
// tolerates.
func syncDoc(s *state, path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	text := string(data)
	sum := fmt.Sprintf("%d:%08x", len(text), fnv32(text))
	abs, _ := filepath.Abs(path)
	if s.content[abs] == sum {
		return false, nil
	}
	if s.content[abs] == "" {
		if err := s.client.EnsureOpened(path, s.server.Language, text); err != nil {
			return false, err
		}
	} else {
		s.client.DidChange(path, text, 0)
	}
	// Recorded after the write, so a failed didChange is retried by the next
	// question rather than believed.
	s.content[abs] = sum
	return true, nil
}

func fnv32(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// Diagnostics asks the server what is wrong with path and waits up to budget
// for a settled answer.
//
// A budget that runs out is not an error: the best set published so far comes
// back with settled=false, and the caller says so. Reporting "clean" because
// the server was still thinking is the one answer this must never give.
func Diagnostics(ctx context.Context, path string, budget time.Duration) ([]lsp.Diagnostic, bool, error) {
	s, err := client(path)
	if err != nil {
		return nil, false, err
	}
	changed, err := syncDoc(s, path)
	if err != nil {
		return nil, false, err
	}
	before := s.client.DiagnosticStamp(path)
	mu.Lock()
	s.used = time.Now()
	mu.Unlock()
	if !changed && before > 0 {
		// The server has already published a set for exactly this text and
		// nothing has been sent since, so waiting for a new publish would wait
		// for a change that is not coming — the second question of a turn about
		// the same file used to cost the whole budget and then answer empty.
		return s.client.GetDiagnostics(path), true, nil
	}
	diags, settled := s.client.WaitDiagnostics(ctx, path, before, budget, settleWindow)
	return diags, settled, nil
}

// Warm reports whether a server for path is already running, and asks it for
// diagnostics within budget if so.
func Warm(ctx context.Context, path string, budget time.Duration) ([]lsp.Diagnostic, bool) {
	srv, ok := ServerFor(path)
	if !ok {
		return nil, false
	}
	mu.Lock()
	s, ok := running[srv.Language+"\x00"+rootFor(path)]
	mu.Unlock()
	if !ok {
		return nil, false
	}
	changed, err := syncDoc(s, path)
	if err != nil {
		return nil, false
	}
	before := s.client.DiagnosticStamp(path)
	if !changed && before > 0 {
		return s.client.GetDiagnostics(path), true
	}
	diags, settled := s.client.WaitDiagnostics(ctx, path, before, budget, settleWindow)
	return diags, settled
}

// settleWindow is how long the diagnostics must be quiet before they are taken
// as final. A server that publishes twice — an empty set when the document
// opens, then the real one — must not have its first answer returned.
const settleWindow = 250 * time.Millisecond

// Definition asks where the symbol at a 0-based position is declared.
func Definition(ctx context.Context, path string, line, col int, budget time.Duration) (*lsp.Location, error) {
	s, err := client(path)
	if err != nil {
		return nil, err
	}
	if _, err := syncDoc(s, path); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	loc, err := s.client.Definition(ctx, path, line, col)
	mu.Lock()
	s.used = time.Now()
	mu.Unlock()
	return loc, err
}

// References asks where the symbol at a 0-based position is used.
func References(ctx context.Context, path string, line, col int, includeDecl bool, budget time.Duration) ([]lsp.Location, error) {
	s, err := client(path)
	if err != nil {
		return nil, err
	}
	if _, err := syncDoc(s, path); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	locs, err := s.client.References(ctx, path, line, col, includeDecl)
	mu.Lock()
	s.used = time.Now()
	mu.Unlock()
	return locs, err
}
