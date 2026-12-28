// Package tools implements the agent's instruments and the workspace boundary
// every one of them is confined to.
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/dedomorozoff/dmcode/internal/atomicfile"
	"github.com/dedomorozoff/dmcode/internal/lspmgr"
	"github.com/dedomorozoff/dmcode/internal/pathnorm"
	"github.com/dedomorozoff/dmcode/internal/redact"
	"github.com/dedomorozoff/dmcode/internal/sandbox"
	"github.com/dedomorozoff/dmcode/internal/todo"
)

const maxReadBytes = 256 * 1024

// Paging bounds for the tools that walk a tree. defaultPageItems is what a
// caller gets without asking for a size; maxPageItems is the most one call may
// return however it asks.
const (
	defaultPageItems = 200
	maxPageItems     = 2000
)

// maxScannedItems bounds how many results a walk will collect before it gives
// up counting. It exists to bound memory, not to keep responses small — a
// caller paging through a result set never allocates more than one page, but
// the scan behind it does have to remember every hit it counted.
//
// At a hundred thousand hits this is a pattern that matched nearly every line
// of the repository, which is a request no agent makes on purpose. Past the
// ceiling `total` reports what the scan saw, which is why the tool
// descriptions call the ceiling out rather than leaving it implicit.
const maxScannedItems = 100000

// maxContextLines bounds grep's context_lines. Each match may drag 2n+1 lines
// into the response, so an unbounded n turns one page into the whole file.
const maxContextLines = 20

// maxGrepRenderedLines bounds the rendered output of one grep page. Matches are
// capped by the page size, but context is not, so this is the guard that keeps
// a generous context setting from producing an unbounded answer.
const maxGrepRenderedLines = 4000

// root is the directory the session is scoped to. It is empty until SetRoot
// runs, which is the "no boundary configured" case every tool tolerates: the
// agent still works, it just may reach outside.
var (
	rootMu sync.RWMutex
	root   string
)

// SetRoot scopes the tools to dir. Every subsequent path argument is resolved
// against the process working directory first and then checked against this
// root, so a relative path and the absolute path it denotes are treated alike.
//
// A non-nil error means the session carries no boundary, and the reason why —
// the caller decides whether that is fatal.
func SetRoot(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("cannot resolve the working directory: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("cannot use the working directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", abs)
	}
	// Follow symlinks on the root itself so a link in the path does not make
	// every check below compare against a different spelling of the same tree.
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	rootMu.Lock()
	root = abs
	rootMu.Unlock()
	// A language server is rooted at the workspace it indexes, so moving the
	// workspace closes the ones that belong to the old tree: a diagnostic
	// about a file the agent no longer works in is a true answer to a
	// question nobody asked.
	lspmgr.SetRoot(abs)
	return nil
}

// Root reports the directory the tools are confined to, or "" when no boundary
// is configured.
func Root() string {
	rootMu.RLock()
	defer rootMu.RUnlock()
	return root
}

// ErrOutsideRoot is returned when a path argument leaves the workspace. The
// message names both directories so the user can see where the agent tried to
// go, and the fix is obvious from the text alone.
var ErrOutsideRoot = fmt.Errorf("outside the working directory")

// resolve validates a tool path argument and returns the absolute path to use.
// An empty p means the working directory itself.
//
// A relative path is interpreted against the workspace root rather than against
// the process directory. The two are the same in a normal session, but resolving
// against the root is what makes /cd and the boundary impossible to disagree: a
// path means the same thing no matter which directory the process happens to be
// sitting in.
//
// The check is lexical on purpose: resolve() must decide before the file is
// touched, and a path that does not exist yet (write_file) has no symlink to
// resolve. A symlink inside the tree is therefore the known soft spot — the
// alternative is refusing to create any file that does not exist yet, which
// would break write_file outright.
//
// A *failed* lexical check is not final, because the root is stored with its
// links followed and the argument may not be: SetRoot canonicalises its side and
// nothing canonicalises this one, so a path spelled /var/... against a root
// spelled /private/var/... — or an 8.3 short name against its long form — reads
// as a stranger to a boundary that is looking at the very same directory. So a
// refusal is retried with both sides in one spelling, which is pathnorm's whole
// job. The path handed back is still the caller's: canonical is only ever
// something to compare, never something to open.
func resolve(p string) (string, error) {
	if p == "" {
		p = "."
	}
	base := Root()
	if base != "" && !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path %q: %w", p, err)
	}
	if base == "" {
		return abs, nil
	}
	if err := insideRoot(base, abs); err != nil {
		if real := pathnorm.Canonical(abs); real != abs && insideRoot(base, real) == nil {
			return abs, nil
		}
		return "", fmt.Errorf("%s is %w: %s", p, ErrOutsideRoot, base)
	}
	return abs, nil
}

// insideRoot reports whether abs sits under base. It is the lexical half of
// resolve, kept separate so the symlink-aware re-check below can reuse it.
func insideRoot(base, abs string) error {
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		// Different volumes on Windows, so there is no relative path at all;
		// that can only mean the two are unrelated trees.
		return fmt.Errorf("%s is %w: %s", abs, ErrOutsideRoot, base)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is %w: %s", abs, ErrOutsideRoot, base)
	}
	return nil
}

// withinRootAfterLinks re-checks an existing filesystem entry against the
// boundary after following its symlinks. resolve() is lexical on purpose — it
// must decide before the file is touched, and a path that does not exist yet
// has no link to resolve — so the tools that actually open something call this
// to close the gap the lexical check leaves open: a symlink inside the tree
// that points out of it.
func withinRootAfterLinks(abs string) error {
	base := Root()
	if base == "" {
		return nil
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// Nothing to follow: a missing path is write_file's normal case, and
		// the lexical check already covered what exists of it.
		return nil
	}
	if err := insideRoot(base, real); err != nil {
		return fmt.Errorf("%s is %w: %s", abs, ErrOutsideRoot, base)
	}
	return nil
}

// ResolveExisting validates a path a *user* named rather than one a tool was
// called with, and returns the absolute path of an existing file inside the
// workspace.
//
// It is exported for the image attachments, which are chosen by the user typing
// or dropping a path rather than by the agent. The boundary applies to them for
// the same reason it applies to read_file: a path that leaves the workspace
// turns a preview of "a screenshot" into a preview of anything on the disk, and
// the picture then goes out to a model. Both halves of resolve's job are here —
// the lexical check and the re-check after symlinks — because unlike
// write_file this path must exist, so the second check has nothing to excuse.
//
// The workspace can be left behind deliberately: screenshots live in
// ~/Pictures or on the Desktop as often as in the project. That is what
// AllowOutside is for.
func ResolveExisting(p string, allowOutside bool) (string, error) {
	abs, err := resolve(p)
	if err != nil {
		if !allowOutside || !errors.Is(err, ErrOutsideRoot) {
			return "", err
		}
		// Re-resolve without the boundary rather than reaching past resolve:
		// filepath.Abs on its own is the whole of what resolve adds when no root
		// is set, and going through it keeps the two paths agreeing on what a
		// relative path means.
		if !filepath.IsAbs(p) {
			p = filepath.Join(Root(), p)
		}
		if abs, err = filepath.Abs(p); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a folder, not an image", p)
	}
	if err := withinRootAfterLinks(abs); err != nil && !allowOutside {
		return "", err
	}
	return abs, nil
}

// existingAncestor returns the deepest ancestor of dir, starting with dir
// itself, that exists on disk. A parent chain can be longer than what resolve
// saw, and every existing element of it is a place a symlink may hide.
func existingAncestor(dir string) string {
	for {
		if _, err := os.Lstat(dir); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
	}
}

// checkPatternRoot validates the directory a glob pattern is rooted at. Only the
// part before the first wildcard is a real path — "src/**/*.go" roots at "src",
// "*.go" and "../*.go" root at the working directory and one level up — so the
// segment is trimmed to the last separator and handed to resolve.
func checkPatternRoot(pattern string) error {
	// A pattern anchored at a filesystem root is never inside the workspace.
	// It has to be caught here rather than left to resolve: on Windows
	// filepath.IsAbs treats "\etc\passwd" as *relative* (a rooted path still
	// needs a volume name to count as absolute), so resolve would join it onto
	// the root and wave it through as workspace-local.
	if strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, `\`) {
		return fmt.Errorf("%s is %w: %s", pattern, ErrOutsideRoot, Root())
	}
	cleaned := filepath.Clean(filepath.FromSlash(pattern))
	cut := strings.IndexAny(cleaned, "*?[")
	if cut < 0 {
		cut = len(cleaned)
	}
	root := cleaned[:cut]
	i := strings.LastIndexAny(root, `/\`)
	switch {
	case i < 0:
		// No separator at all ("*.go"): the pattern sits in the working
		// directory itself.
		root = "."
	case i == 0:
		// The pattern is anchored at the filesystem root ("/etc/passwd"). Keep
		// the separator: dropping it would leave an empty root, which resolve
		// reads as "." and would wave the pattern through as workspace-local.
		root = cleaned[:1]
	default:
		root = root[:i]
	}
	_, err := resolve(root)
	return err
}

// The argument structs below mark optional fields with `omitempty` because
// jsonschema-go infers a struct's schema from its fields: without it every
// field becomes a *required* one, and the model is told it must pass
// limit_lines and recursive on every call. That is a contract it cannot honour
// — it does not know the defaults — so it either invents values or repeats the
// call. The zero value is the documented default for each of these.

type readFileArgs struct {
	Path   string `json:"path" jsonschema:"The file to read, relative to the workspace root."`
	Offset int    `json:"offset_line,omitempty" jsonschema:"The number of the first line to return, counting from one. Leave it out to start at the beginning; to carry on, pass the next_offset the last answer gave you."`
	Limit  int    `json:"limit_lines,omitempty" jsonschema:"How many lines to return at most. Leave it out and the whole file comes back, or as much of it as fits in one page."`
}

// readFileResult is what the model gets back.
//
// StartLine and NextOffset are there so that the model never has to count.
// The line a page begins at is a fact the tool knows and the model does not,
// and a page that did not say so left the model unable to say what line number
// it was looking at — which is a citation without a line, and a citation
// without a line is not a place the user can open.
type readFileResult struct {
	Content    string `json:"content"`
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated"`
	// Hash is a short fingerprint of the whole file as it was read. Passing it
	// as expected_hash to edit_file or write_file makes the write refuse when
	// somebody else changed the file since this read, instead of overwriting it.
	Hash string `json:"hash,omitempty"`
	// StartLine is the number of the first line in Content, counted the way
	// a line is counted everywhere else: from one.
	StartLine int `json:"start_line"`
	// NextOffset is the offset_line to pass for the page after this one. It
	// is absent when there is no next page, and it is a value the model can
	// hand straight back rather than one it has to work out from a line count.
	NextOffset int `json:"next_offset,omitempty"`
}

func readFile(ctx agent.Context, in readFileArgs) (readFileResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return readFileResult{}, err
	}
	if err := withinRootAfterLinks(path); err != nil {
		return readFileResult{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return readFileResult{}, err
	}
	// The whole file is read so the line count is honest and offset_line can
	// page across it. Capping before the split — as an earlier version did —
	// made total_lines the count of the truncated tail and meant a file over
	// the cap could never be read past its first 256 KB, which is exactly the
	// "large file" the tool's own description points offset_line at.
	lines := strings.Split(string(data), "\n")
	total := len(lines)

	// offset_line is the number of the first line to return, which is how a
	// model reads a line number. Zero and one both mean the beginning: a
	// model that has not been told the convention should not have to guess
	// which of the two the tool wants.
	start := 0
	if in.Offset > 1 {
		start = in.Offset - 1
	}
	if start >= total {
		return readFileResult{Content: "", TotalLines: total, StartLine: total + 1, Hash: contentHash(data)}, nil
	}

	end := total
	limitHit := false
	if in.Limit > 0 && start+in.Limit < total {
		end = start + in.Limit
		limitHit = true
	}

	// The page is put together a line at a time rather than joined and cut
	// afterwards. Joining first and cutting the string is what left the tool
	// unable to say how many lines it had actually returned, and it cut a rune
	// in half when the cap landed inside a multi-byte character.
	var b strings.Builder
	returned := 0
	cut := false
	for i := start; i < end; i++ {
		line := lines[i]
		need := len(line)
		if returned > 0 {
			need++ // the newline in front of it
		}
		if b.Len()+need > maxReadBytes {
			cut = true
			break
		}
		if returned > 0 {
			b.WriteString("\n")
		}
		b.WriteString(line)
		returned++
	}
	content := b.String()
	if returned == 0 && start < total {
		// A single line longer than the cap. What fits is handed over and the
		// page says it is truncated: there is no way to continue inside a
		// line, so the next page starts after it.
		content = cutRunes(lines[start], maxReadBytes)
		returned = 1
		cut = true
	}

	res := readFileResult{
		Content:    content,
		TotalLines: total,
		Truncated:  limitHit || cut,
		StartLine:  start + 1,
		Hash:       contentHash(data),
	}
	if res.Truncated && returned > 0 {
		res.NextOffset = start + returned + 1
	}
	return res, nil
}

func contentHash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// checkExpectedHash refuses a write when the file on disk is not the version
// the model read. The answer names the file and says to read it again, because
// retrying the same write against text that changed underneath is how a
// concurrent edit gets silently overwritten.
func checkExpectedHash(rel string, want string, data []byte) error {
	if want == "" {
		return nil
	}
	if got := contentHash(data); got != want {
		return fmt.Errorf("%s changed since it was read (expected hash %s, found %s): read the file again before writing, then retry with the new hash", rel, want, got)
	}
	return nil
}

// cutRunes shortens s to at most n bytes without leaving half a character at
// the end. A rune cut in half is a replacement character in the model's
// context, and it is the one byte the model cannot read past.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

type writeFileArgs struct {
	Path    string `json:"path" jsonschema:"The file to write, relative to the workspace root. Parent directories are created if they are missing."`
	Content string `json:"content" jsonschema:"The whole new content of the file."`
	// ExpectedHash is the hash read_file reported for the version the model
	// based its content on. Empty means the write is unconditional.
	ExpectedHash string `json:"expected_hash,omitempty" jsonschema:"The hash read_file returned for the version you edited. When given, the write is refused if the file changed since that read, so a concurrent edit is not overwritten."`
}
type writeFileResult struct {
	BytesWritten   int           `json:"bytes_written"`
	Diff           string        `json:"diff,omitempty"`
	Diagnostics    string        `json:"diagnostics,omitempty"`
	AutoVerify     *verifyResult `json:"auto_verify,omitempty"`
	AutoVerifyHint string        `json:"auto_verify_hint,omitempty"`
}

func writeFile(ctx agent.Context, in writeFileArgs) (writeFileResult, error) {
	return writeFileCtx(ctx, in)
}

// writeFileCtx is the body, taking the plain context.Context the tests can
// build. The tool wrapper needs an agent.Context for its signature; nothing in
// the body does, and a test that had to fake sixteen methods to check whether a
// write carries diagnostics would stop being a test of the write.
func writeFileCtx(ctx context.Context, in writeFileArgs) (writeFileResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return writeFileResult{}, err
	}
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		// The check runs on the deepest ancestor that exists, and again on the
		// directory itself once MkdirAll has created the rest: a middle element
		// that is a symlink would otherwise move the write outside the root
		// without resolve ever seeing it.
		if err := withinRootAfterLinks(existingAncestor(dir)); err != nil {
			return writeFileResult{}, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return writeFileResult{}, err
		}
		if err := withinRootAfterLinks(dir); err != nil {
			return writeFileResult{}, err
		}
	}
	if in.ExpectedHash != "" {
		cur, rerr := os.ReadFile(path)
		if rerr != nil {
			return writeFileResult{}, fmt.Errorf("%s cannot be checked against its hash: %v; read the file again before writing", in.Path, rerr)
		}
		if err := checkExpectedHash(in.Path, in.ExpectedHash, cur); err != nil {
			return writeFileResult{}, err
		}
	}
	// A write whose result is the file that is already there changes nothing,
	// so it is not counted, journaled or given a line ending of its own.
	if cur, rerr := os.ReadFile(path); rerr == nil && bytes.Equal(cur, []byte(in.Content)) {
		return writeFileResult{BytesWritten: 0}, nil
	}
	before, err := writeFileAtomic(path, []byte(in.Content))
	if err != nil {
		return writeFileResult{}, err
	}
	diags := lspNote(ctx, path)
	av, hint := autoVerifyAfterWrite(ctx)
	return writeFileResult{
		BytesWritten:   len(in.Content),
		Diff:           DiffBlock(in.Path, before, in.Content),
		Diagnostics:    diags,
		AutoVerify:     av,
		AutoVerifyHint: hint,
	}, nil
}

// writeFileBytes writes data through a temporary file in the target directory
// and a rename, so an unexpected exit cannot leave a truncated or half-written
// file behind. The rename and the mode preservation live in atomicfile, which
// the editor uses too: one writer, so a write_file and a ctrl+s cannot come
// back with different permissions.
//
// It is the raw writer with no side effects: neither the change tally nor the
// undo journal sees this write. Those belong in writeFileAtomic, which wraps it
// — and in restoreFile, which must undo a change without becoming one.
func writeFileBytes(path string, data []byte) error {
	return atomicfile.Write(path, data)
}

// writeFileAtomic writes data through writeFileBytes and keeps the session's
// two records of what it did: the change tally and the undo journal.
//
// This is the single point every write passes through — write_file, edit_file
// and the batch edits all land here — so no write can reach disk without being
// counted *and* without being recorded for ctrl+z to take back. Doing it here
// rather than in each tool is what keeps the two seams from drifting apart:
// a write that reached the tally but not the journal could be counted and then
// not undone, which is the panel's lie again in a different tense.
func writeFileAtomic(path string, data []byte) (string, error) {
	// What is being replaced, read before the rename. A read failure other than
	// "not there" is not fatal to the write: the tool's job is to write, and
	// refusing to overwrite a file that cannot be read would be a worse outcome
	// than a tally that undercounts. The failure is therefore swallowed and the
	// write counted as wholly additive.
	before, _ := readIfExists(path)
	_, statErr := os.Stat(path)
	existed := statErr == nil

	if err := writeFileBytes(path, data); err != nil {
		return before, err
	}
	recordChange(path, before, string(data))
	pushUndo(undoEntry{kind: undoWrite, path: path, before: before, existed: existed})
	return before, nil
}

// editItem is one replacement inside a batch of edits. It is the same shape as
// a single edit_file call's old_string/new_string pair, so a model that has
// learned the simple form already knows the batch form.
type editItem struct {
	OldString  string `json:"old_string" jsonschema:"The text to replace. It must be unique in the file unless replace_all is true."`
	NewString  string `json:"new_string" jsonschema:"The text to put in its place."`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"Replace every occurrence instead of insisting the old text is unique."`
}

type editFileArgs struct {
	Path       string `json:"path" jsonschema:"The file to edit, relative to the workspace root."`
	OldString  string `json:"old_string,omitempty" jsonschema:"The text to replace. It must be unique in the file unless replace_all is true; if it is not there at all, a whitespace-tolerant match is tried."`
	NewString  string `json:"new_string,omitempty" jsonschema:"The text to put in its place."`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"Replace every occurrence instead of insisting the old text is unique."`
	// Edits applies several replacements to the file in one call, in order,
	// and writes once. A model editing five lines of one file spends one round
	// trip instead of five, and the transcript shows one diff block instead of
	// five rewrites. When it is set, old_string/new_string are ignored.
	Edits        []editItem `json:"edits,omitempty" jsonschema:"Several replacements in one call, applied in order and written once. Use it instead of old_string/new_string when a file needs more than one change; the two are ignored when this is set."`
	ExpectedHash string     `json:"expected_hash,omitempty" jsonschema:"The hash read_file returned for the version you are editing. When given, the edit is refused if the file changed since that read, so a concurrent edit is not overwritten."`
}
type editFileResult struct {
	Replacements   int           `json:"replacements"`
	Diff           string        `json:"diff,omitempty"`
	Diagnostics    string        `json:"diagnostics,omitempty"`
	AutoVerify     *verifyResult `json:"auto_verify,omitempty"`
	AutoVerifyHint string        `json:"auto_verify_hint,omitempty"`
}

func editFile(ctx agent.Context, in editFileArgs) (editFileResult, error) {
	return editFileCtx(ctx, in)
}

func editFileCtx(ctx context.Context, in editFileArgs) (editFileResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return editFileResult{}, err
	}
	if err := withinRootAfterLinks(path); err != nil {
		return editFileResult{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return editFileResult{}, err
	}
	if err := checkExpectedHash(in.Path, in.ExpectedHash, data); err != nil {
		return editFileResult{}, err
	}
	src := string(data)

	write := func(content string, reps int) (editFileResult, error) {
		// A replacement that produces the same bytes touches nothing.
		if content == src {
			return editFileResult{Replacements: reps}, nil
		}
		before, err := writeFileAtomic(path, []byte(content))
		if err != nil {
			return editFileResult{}, err
		}
		diags := lspNote(ctx, path)
		av, hint := autoVerifyAfterWrite(ctx)
		return editFileResult{
			Replacements:   reps,
			Diff:           DiffBlock(in.Path, before, content),
			Diagnostics:    diags,
			AutoVerify:     av,
			AutoVerifyHint: hint,
		}, nil
	}

	// The batch form works on the in-memory copy and writes only when every
	// edit has landed, so a call that fails half-way changes nothing on disk:
	// an edit_file that applied three of five replacements and then errored
	// would leave the file in a state no diff describes. Each edit sees the
	// result of the ones before it, which is what lets later edits anchor on
	// text the earlier ones introduced.
	if len(in.Edits) > 0 {
		cur := src
		total := 0
		for i, e := range in.Edits {
			out, n, err := editOne(cur, e.OldString, e.NewString, e.ReplaceAll)
			if err != nil {
				return editFileResult{}, fmt.Errorf("edit %d failed in %s: %w", i+1, in.Path, err)
			}
			cur, total = out, total+n
		}
		return write(cur, total)
	}

	out, n, err := editOne(src, in.OldString, in.NewString, in.ReplaceAll)
	if err != nil {
		return editFileResult{}, fmt.Errorf("%s: %w", in.Path, err)
	}
	return write(out, n)
}

// editOne applies one replacement to src and returns the new content and how
// many replacements were made.
//
// Three strategies are tried in order: the exact match, then the same match on
// newline-normalised text (Windows files carry \r\n while models quote \n), and
// finally a whitespace-tolerant line-granular match — the fuzzy path, which is
// what makes a snippet quoted with spaces against a tab-indented file land.
// An old_string found more than once refuses a single replacement, exactly as
// a whole-file edit_file call does; replace_all replaces every occurrence.
func editOne(src, oldS, newS string, replaceAll bool) (string, int, error) {
	if oldS == "" {
		return src, 0, fmt.Errorf("old_string is empty")
	}

	// 1. Exact match.
	if replaceAll {
		if n := strings.Count(src, oldS); n > 0 {
			return strings.ReplaceAll(src, oldS, newS), n, nil
		}
	} else {
		idx := strings.Index(src, oldS)
		if idx >= 0 {
			if strings.Index(src[idx+1:], oldS) >= 0 {
				return src, 0, fmt.Errorf("old_string matches multiple locations; include more context or set replace_all")
			}
			return src[:idx] + newS + src[idx+len(oldS):], 1, nil
		}
	}

	// 2. Newline-normalised (\r\n <-> \n) for Windows/Unix compatibility.
	hasCRLF := strings.Contains(src, "\r\n")
	normSrc := strings.ReplaceAll(src, "\r\n", "\n")
	normOld := strings.ReplaceAll(oldS, "\r\n", "\n")
	normNew := strings.ReplaceAll(newS, "\r\n", "\n")
	if replaceAll {
		if n := strings.Count(normSrc, normOld); n > 0 {
			normSrc = strings.ReplaceAll(normSrc, normOld, normNew)
			if hasCRLF {
				normSrc = strings.ReplaceAll(normSrc, "\n", "\r\n")
			}
			return normSrc, n, nil
		}
	} else {
		idx := strings.Index(normSrc, normOld)
		if idx >= 0 {
			if strings.Index(normSrc[idx+1:], normOld) >= 0 {
				return normSrc, 0, fmt.Errorf("old_string matches multiple locations; include more context or set replace_all")
			}
			normSrc = normSrc[:idx] + normNew + normSrc[idx+len(normOld):]
			if hasCRLF {
				normSrc = strings.ReplaceAll(normSrc, "\n", "\r\n")
			}
			return normSrc, 1, nil
		}
	}

	// 3. Whitespace-normalized, line-granular match.
	count, out, err := fuzzyReplace(src, oldS, newS, replaceAll)
	if err != nil {
		return src, 0, err
	}
	if count == 1 {
		return out, 1, nil
	}
	if count > 1 && replaceAll {
		return out, count, nil
	}
	if count > 1 {
		return src, 0, fmt.Errorf("old_string matches multiple locations; include more context or set replace_all")
	}
	return src, 0, fmt.Errorf("old_string not found")
}

// leadingWS returns the indentation prefix of a single line.
func leadingWS(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}

// fuzzyReplace finds matches of oldS in src where every line agrees once
// whitespace runs are collapsed, and returns the file with each match replaced
// by newS. Matching is whole-line: a window of consecutive file lines must
// correspond line for line to old_string, which keeps surrounding text on the
// first and last lines intact. Returned count is the number of matches found;
// out is meaningful only when count is 1 or replaceAll was requested (count > 1).
func fuzzyReplace(src, oldS, newS string, replaceAll bool) (int, string, error) {
	if strings.TrimSpace(oldS) == "" {
		return 0, "", fmt.Errorf("old_string is empty")
	}
	crlf := strings.Contains(src, "\r\n")
	lines := strings.Split(src, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	split := func(s string) []string {
		return strings.Split(strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
	}
	oldLines := split(oldS)
	newLines := split(newS)

	norm := make([]string, len(lines))
	for i, l := range lines {
		norm[i] = strings.Join(strings.Fields(l), " ")
	}
	normOld := make([]string, len(oldLines))
	for i, l := range oldLines {
		normOld[i] = strings.Join(strings.Fields(l), " ")
	}

	type span struct{ start, end int }
	var spans []span
	for i := 0; i+len(normOld) <= len(norm); i++ {
		ok := true
		for k := range normOld {
			if norm[i+k] != normOld[k] {
				ok = false
				break
			}
		}
		if ok {
			spans = append(spans, span{i, i + len(normOld)})
			if !replaceAll {
				if len(spans) > 1 {
					break
				}
				i += len(normOld) - 1
			} else {
				i += len(normOld) - 1
			}
		}
	}
	if len(spans) == 0 {
		return 0, "", nil
	}

	var out []string
	prev := 0
	for _, sp := range spans {
		out = append(out, lines[prev:sp.start]...)
		window := lines[sp.start:sp.end]
		block := make([]string, len(newLines))
		for k, nl := range newLines {
			if strings.Join(strings.Fields(nl), " ") == "" {
				block[k] = ""
				continue
			}
			ws := ""
			if k < len(window) {
				ws = leadingWS(window[k])
			}
			if ws == "" {
				// Expanding one file line into several: give the followers the
				// indentation of the line they grow out of.
				ws = leadingWS(window[0])
			}
			block[k] = ws + strings.TrimLeft(nl, " \t")
		}
		out = append(out, block...)
		prev = sp.end
	}
	out = append(out, lines[prev:]...)
	joined := strings.Join(out, "\n")
	if crlf {
		joined = strings.ReplaceAll(joined, "\n", "\r\n")
	}
	return len(spans), joined, nil
}

// isIgnoredDir returns true if directory should be skipped (VCS / vendor / caches).
//
// The list is deliberately short and every entry is a directory no project keeps
// source in. `build`, `bin` and `obj` are the obvious omissions and stay out on
// purpose: all three hold real code in enough projects that skipping them would
// hide the very code a reader was sent to find. Generated output — dist, target,
// out, the virtualenvs and the tool caches — is unambiguous in a way, and a
// single checked-in .exe in dist/ was enough to make a Go project's map claim it
// was twelve percent executable.
func isIgnoredDir(name string) bool {
	switch name {
	case ".git", ".crush", ".hg", ".svn", "node_modules", ".idea", ".vscode", "vendor",
		"dist", "target", "out", ".next", ".nuxt", ".turbo", ".cache", ".gradle",
		".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache":
		return true
	default:
		return false
	}
}

// page is the shape by which every walk-based tool reports a slice of its
// result set.
//
// It exists because a truncated result with no way to continue is worse than
// no limit at all: the model is told "... (truncated)", has nothing to ask
// for with, and the only thing left to try is the same call again — which
// returns the same truncation, forever. NextOffset is the way out, so it is
// carried on every result rather than left to the caller to compute.
type page struct {
	// Offset is where this page starts in the result set, and the value to
	// pass back as `offset` to continue.
	Offset int `json:"offset"`
	// Returned is how many items this page holds.
	Returned int `json:"returned"`
	// Total is how many items exist in the whole set.
	Total int `json:"total"`
	// NextOffset is the offset of the following page. It is 0 when the set is
	// exhausted, so Truncated is the field to branch on.
	NextOffset int `json:"next_offset"`
	// Truncated is true when items remain after this page.
	Truncated bool `json:"truncated"`
}

// pageWindow resolves an offset/limit pair against a set of n items and
// describes the window that came out, so a caller cannot report a page it did
// not take.
func pageWindow(n, offset, limit int) (start, end int, p page) {
	if offset < 0 {
		offset = 0
	}
	if offset > n {
		offset = n
	}
	// A limit of zero or less means "no preference", not "nothing": the model
	// that did not think about paging should still get a page, not an empty
	// answer it cannot interpret.
	if limit <= 0 {
		limit = defaultPageItems
	}
	if limit > maxPageItems {
		limit = maxPageItems
	}
	end = offset + limit
	if end > n {
		end = n
	}
	p = page{Offset: offset, Returned: end - offset, Total: n, Truncated: end < n}
	if p.Truncated {
		p.NextOffset = end
	}
	return offset, end, p
}

type listDirArgs struct {
	Path      string `json:"path,omitempty" jsonschema:"The directory to list, relative to the workspace root. Leave it out for the root itself."`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"Walk the whole tree and return file paths instead of one directory's entries."`
	Offset    int    `json:"offset,omitempty" jsonschema:"Where to start in the result. Pass the next_offset the last answer gave you to carry on."`
	Limit     int    `json:"limit,omitempty" jsonschema:"How many entries to return at most. Default 200."`
}
type listDirResult struct {
	Entries string `json:"entries"`
	page
}

func listDir(ctx agent.Context, in listDirArgs) (listDirResult, error) {
	dir, err := resolve(in.Path)
	if err != nil {
		return listDirResult{}, err
	}
	// Both branches collect the whole set and then take a window out of it.
	// Counting first is what makes `total` and `next_offset` trustworthy; the
	// alternative — stop at the cap and say "truncated" — is what left the
	// agent with nothing to ask for.
	var items []string
	if !in.Recursive {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return listDirResult{}, err
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if e.IsDir() && isIgnoredDir(e.Name()) {
				continue
			}
			if e.IsDir() {
				items = append(items, e.Name()+"/")
			} else {
				items = append(items, e.Name())
			}
		}
	} else {
		err = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if isIgnoredDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if len(items) >= maxScannedItems {
				return filepath.SkipAll
			}
			items = append(items, filepath.ToSlash(path))
			return nil
		})
		if err != nil {
			return listDirResult{}, err
		}
		// Only the recursive walk is unordered, and a paginated set nobody can
		// page predictably is a set that will be paged wrongly.
		sort.Strings(items)
	}

	start, end, p := pageWindow(len(items), in.Offset, in.Limit)
	return listDirResult{
		Entries: strings.Join(items[start:end], "\n"),
		page:    p,
	}, nil
}

type grepArgs struct {
	Pattern string `json:"pattern" jsonschema:"The regular expression to search for."`
	Path    string `json:"path,omitempty" jsonschema:"Where to search, relative to the workspace root. Leave it out for the whole workspace."`
	Glob    string `json:"glob,omitempty" jsonschema:"Only search files whose name matches this pattern, like '*.go'."`
	// ContextLines asks for that many lines either side of each match. It is
	// what makes grep an answer rather than a list of line numbers: reading
	// what surrounds a hit is the whole point, and doing it one read_file per
	// hit is a round trip per line.
	ContextLines int `json:"context_lines,omitempty" jsonschema:"How many lines to show either side of each match. Ask for it — the lines around a hit are usually the answer, and a bare line number is not."`
	Offset       int `json:"offset,omitempty" jsonschema:"Where to start in the result. Pass the next_offset the last answer gave you to carry on."`
	Limit        int `json:"limit,omitempty" jsonschema:"How many matches to return at most. Default 200."`
}
type grepResult struct {
	Matches string `json:"matches"`
	page
}

// grepHit is a match found by the scan, kept as a position rather than as text:
// the scan has to count every hit to report an honest total, but only the page
// that comes back should ever be turned into a string.
type grepHit struct {
	path string // slash-separated, absolute
	line int    // 1-based
}

func grep(ctx agent.Context, in grepArgs) (grepResult, error) {
	re, err := regexp.Compile(in.Pattern)
	if err != nil {
		return grepResult{}, fmt.Errorf("invalid regex: %w", err)
	}
	root, err := resolve(in.Path)
	if err != nil {
		return grepResult{}, err
	}
	var fileFilter *regexp.Regexp
	if in.Glob != "" {
		if fileFilter, err = regexp.Compile(globToRegex(in.Glob)); err != nil {
			return grepResult{}, fmt.Errorf("invalid glob: %w", err)
		}
	}

	context := min(max(in.ContextLines, 0), maxContextLines)

	var hits []grepHit
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if isIgnoredDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if fileFilter != nil && !fileFilter.MatchString(d.Name()) {
			return nil
		}
		// WalkDir does not descend into symlinked directories, but it still
		// reports a symlinked file, and reading it would follow the link to
		// content outside the workspace. Such an entry is skipped, not matched.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil || len(data) > maxReadBytes {
			return nil
		}
		if strings.ContainsRune(string(data[:min(4096, len(data))]), 0) {
			return nil
		}
		for i, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			if re.MatchString(line) {
				hits = append(hits, grepHit{path: filepath.ToSlash(path), line: i + 1})
				if len(hits) >= maxScannedItems {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return grepResult{}, err
	}
	// The walk visits files in directory order, so two pages would not line up
	// on the same hits. Sorting is what makes offset mean "the same thing" on
	// every call.
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].path != hits[j].path {
			return hits[i].path < hits[j].path
		}
		return hits[i].line < hits[j].line
	})

	start, end, p := pageWindow(len(hits), in.Offset, in.Limit)
	matches := renderGrepPage(hits[start:end], context)
	return grepResult{Matches: matches, page: p}, nil
}

// renderGrepPage writes the page's matches, each with its context window.
//
// Two details make the output readable rather than merely complete: a context
// line already shown for a neighbouring match is not repeated, so overlapping
// windows cost nothing; and context lines are marked with "-" where a match is
// marked with ":", which is what GNU grep does and what a reader can pattern
// on to tell what matched from what was merely nearby.
func renderGrepPage(hits []grepHit, context int) string {
	if len(hits) == 0 {
		return ""
	}
	// Only the files this page actually touches are read, and each is read
	// once however many of its lines the page covers.
	loaded := map[string][]string{}
	readFileLines := func(path string) []string {
		if lines, ok := loaded[path]; ok {
			return lines
		}
		var lines []string
		if data, err := os.ReadFile(filepath.FromSlash(path)); err == nil {
			lines = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		}
		loaded[path] = lines
		return lines
	}

	var b strings.Builder
	// printed is the last 1-based line already emitted per file, so a window
	// that overlaps the previous one starts where it left off.
	printed := map[string]int{}
	rendered := 0
	for _, h := range hits {
		lines := readFileLines(h.path)
		if len(lines) == 0 {
			continue
		}
		lo := max(h.line-1-context, 0)
		hi := min(h.line+context, len(lines))
		for i := lo; i < hi; i++ {
			n := i + 1
			if n <= printed[h.path] {
				continue
			}
			if rendered >= maxGrepRenderedLines {
				b.WriteString("... (output truncated: rerun with a smaller limit)\n")
				return b.String()
			}
			printed[h.path] = n
			rendered++
			sep := "-"
			if n == h.line {
				sep = ":"
			}
			fmt.Fprintf(&b, "%s%s%d%s %s\n", h.path, sep, n, sep, truncate(lines[i], 200))
		}
	}
	return b.String()
}

func globToRegex(g string) string {
	var b strings.Builder
	b.WriteString("^")
	// Normalize slashes
	g = strings.ReplaceAll(g, "\\", "/")
	runes := []rune(g)
	n := len(runes)
	for i := 0; i < n; i++ {
		// Handle "/**/"
		if i+3 < n && runes[i] == '/' && runes[i+1] == '*' && runes[i+2] == '*' && runes[i+3] == '/' {
			b.WriteString("(?:/|/.*/)")
			i += 3
			continue
		}
		// Handle leading "**/"
		if i == 0 && i+2 < n && runes[0] == '*' && runes[1] == '*' && runes[2] == '/' {
			b.WriteString("(?:.*/)?")
			i += 2
			continue
		}
		// Handle trailing "/**"
		if i+2 < n && runes[i] == '/' && runes[i+1] == '*' && runes[i+2] == '*' && i+3 == n {
			b.WriteString("(?:/.*)?")
			i += 2
			continue
		}
		// Handle standalone "**"
		if i+1 < n && runes[i] == '*' && runes[i+1] == '*' {
			b.WriteString(".*")
			i++
			continue
		}
		// Handle standalone "*"
		if runes[i] == '*' {
			b.WriteString("[^/\\\\]*")
			continue
		}
		if runes[i] == '?' {
			b.WriteString("[^/\\\\]")
			continue
		}
		switch runes[i] {
		case '.', '(', ')', '[', ']', '{', '}', '^', '$', '+', '|', '\\':
			b.WriteString("\\" + string(runes[i]))
		case '/':
			b.WriteString("[/\\\\]")
		default:
			b.WriteRune(runes[i])
		}
	}
	b.WriteString("$")
	return b.String()
}

type globArgs struct {
	Pattern string `json:"pattern" jsonschema:"The glob to match, like 'src/*.go' or '**/*.md'."`
	Offset  int    `json:"offset,omitempty" jsonschema:"Where to start in the result. Pass the next_offset the last answer gave you to carry on."`
	Limit   int    `json:"limit,omitempty" jsonschema:"How many files to return at most. Default 200."`
}
type globResult struct {
	Files string `json:"files"`
	page
}

func glob(ctx agent.Context, in globArgs) (globResult, error) {
	pattern := in.Pattern
	// The pattern's leading directory is a real path argument and must clear the
	// workspace boundary, but the *result* stays relative: the agent reads these
	// back to pass to read_file, and "-relative" output keeps that round trip
	// working whichever directory the session was started in.
	if err := checkPatternRoot(pattern); err != nil {
		return globResult{}, err
	}
	// Everything else in the package resolves against the workspace root, and
	// glob used to be the exception: it walked the process directory. The two
	// coincide only because /cd moves both, which is a coincidence to rely on
	// rather than a property to depend on — and it is why this tool alone could
	// not be tested without changing directory underneath it.
	root, err := resolve("")
	if err != nil {
		return globResult{}, err
	}
	var matches []string
	// If pattern contains ** or path separators, perform recursive walk matching
	if strings.Contains(pattern, "**") || strings.Contains(pattern, "/") || strings.Contains(pattern, "\\") {
		rePattern, err := regexp.Compile(globToRegex(filepath.ToSlash(pattern)))
		if err != nil {
			return globResult{}, fmt.Errorf("invalid glob pattern: %w", err)
		}
		prefix := filepath.ToSlash(root) + "/"
		err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if isIgnoredDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			slashPath := filepath.ToSlash(path)
			relative := strings.TrimPrefix(slashPath, prefix)
			// Matched against both spellings so "src/*.go" and "./src/*.go"
			// behave the way the caller wrote them.
			if rePattern.MatchString(relative) || rePattern.MatchString("./"+relative) {
				if len(matches) >= maxScannedItems {
					return filepath.SkipAll
				}
				matches = append(matches, relative)
			}
			return nil
		})
		if err != nil {
			return globResult{}, err
		}
	} else {
		found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil {
			return globResult{}, err
		}
		prefix := filepath.ToSlash(root) + "/"
		for _, p := range found {
			matches = append(matches, strings.TrimPrefix(filepath.ToSlash(p), prefix))
		}
	}
	sort.Strings(matches)
	start, end, p := pageWindow(len(matches), in.Offset, in.Limit)
	return globResult{Files: strings.Join(matches[start:end], "\n"), page: p}, nil
}

func detectShell() (string, []string) {
	if runtime.GOOS == "windows" {
		// Prefer pwsh (PowerShell 7) if installed
		if p, err := exec.LookPath("pwsh"); err == nil {
			return p, []string{"-NoProfile", "-NonInteractive", "-Command"}
		}
		// Check for Git Bash or Cygwin bash explicitly
		for _, bashPath := range []string{
			`C:\Program Files\Git\bin\bash.exe`,
			`C:\cygwin64\bin\bash.exe`,
			`C:\msys64\usr\bin\bash.exe`,
		} {
			if _, err := os.Stat(bashPath); err == nil {
				return bashPath, []string{"-c"}
			}
		}
		// Fallback to Windows PowerShell
		if p, err := exec.LookPath("powershell"); err == nil {
			return p, []string{"-NoProfile", "-NonInteractive", "-Command"}
		}
		return "cmd.exe", []string{"/C"}
	}

	// Unix / POSIX
	if s := os.Getenv("SHELL"); s != "" {
		return s, []string{"-c"}
	}
	if _, err := os.Stat("/bin/sh"); err == nil {
		return "/bin/sh", []string{"-c"}
	}
	return "sh", []string{"-c"}
}

// killGrace is how long a cancelled command may take to close its output pipes
// after the tree was killed.
//
// An orphan that inherited the write end of the pipe keeps CombinedOutput
// reading for ever — the kill lands on the process but not on the wait. The
// grace makes the wait bounded: five seconds is more than any process needs
// to die once it has been signalled, and less than anyone will wait before
// concluding the cancel worked.
const killGrace = 5 * time.Second

// shellCommand builds the command run_command runs: the line inside the
// detected shell, wired so that cancelling the context kills the whole process
// tree rather than only the shell.
//
// exec.CommandContext alone kills the shell; its children survive on Windows
// and keep the output pipes open on every platform, which is how a cancelled
// build used to finish on its own schedule before the turn learned anything.
// Cancel does the tree kill, and WaitDelay bounds the wait when a killed
// descendant still holds a pipe.
func shellCommand(ctx context.Context, command, dir string) *exec.Cmd {
	cmd, _ := shellCommandWithStatus(ctx, command, dir)
	return cmd
}

// shellCommandWithStatus is shellCommand plus the sandbox verdict, so the
// caller can tell the model when an active profile could not be enforced on
// this machine instead of letting it assume the command was confined.
func shellCommandWithStatus(ctx context.Context, command, dir string) (*exec.Cmd, sandbox.Status) {
	shell, flags := detectShell()
	argv := append([]string{shell}, flags...)
	argv = append(argv, command)
	root := Root()
	if root == "" {
		root = dir
	}
	wrapped, status := sandbox.Wrap(argv, sandbox.Spec{
		Profile:      sandbox.Active(),
		Root:         root,
		AllowNetwork: sandbox.AllowNetwork(),
	})
	cmd := exec.CommandContext(ctx, wrapped[0], wrapped[1:]...)
	cmd.Dir = dir
	processTree(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	cmd.WaitDelay = killGrace
	return cmd, status
}

// collectOutput is CombinedOutput with room to attach the kill-job between the
// start and the wait — a job needs a pid, and CombinedOutput keeps its Start
// to itself.
func collectOutput(cmd *exec.Cmd) ([]byte, error) {
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return buf.Bytes(), err
	}
	attachKillJob(cmd)
	err := cmd.Wait()
	releaseKillJob(cmd)
	return buf.Bytes(), err
}

type runCommandArgs struct {
	Command  string `json:"command" jsonschema:"The command line to run in the workspace's shell."`
	WorkDir  string `json:"work_dir,omitempty" jsonschema:"A subdirectory of the workspace to run it in. Leave it out for the root."`
	TimeoutS int    `json:"timeout_seconds,omitempty" jsonschema:"How long to let it run, in seconds. Default 60, at most 600."`
	// Background starts the command and returns at once, with a handle to ask
	// about it later.
	Background bool `json:"background,omitempty" jsonschema:"Start the command and return at once instead of waiting for it. Use it for a build or a test suite that takes longer than a minute: the answer is a handle, and command_output tells you what it has printed and whether it has finished. A command that is killed at the timeout teaches you nothing."`
}

// runCommandResult is what the model gets back.
//
// A backgrounded command answers under a different shape — a handle and a
// status instead of an output — and both are the same struct so that the
// tool has one result type. The fields that do not apply are absent.
type runCommandResult struct {
	Output string `json:"output,omitempty"`
	// Handle is the name of a command running in the background.
	Handle string `json:"handle,omitempty"`
	// Status is "running" for a backgrounded command.
	Status string `json:"status,omitempty"`
	// Command is the line that was started, so the handle means something.
	Command string `json:"command,omitempty"`
	// Seconds is the ceiling the command runs under.
	Seconds int `json:"seconds,omitempty"`
	// ExitCode is the process exit status when it was not zero. The audit log
	// reads it from the result; a successful command omits the field.
	ExitCode int `json:"exit_code,omitempty"`
}

func runCommand(ctx agent.Context, in runCommandArgs) (runCommandResult, error) {
	// The gate, before the shell starts. A command that is refused is a
	// refusal, not a failure, and the answer says what to do instead — a
	// refusal that only says "no" leaves the model to invent a workaround, and
	// the workaround is usually worse than the thing that was refused.
	if r, ok := refuseCommand(in.Command); ok {
		return runCommandResult{}, fmt.Errorf("dmcode will not run this: %s — %s", r.what, r.instead)
	}
	timeout := time.Duration(in.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	workDir := in.WorkDir
	if workDir == "" {
		workDir = "."
	}
	dir, err := resolve(workDir)
	if err != nil {
		return runCommandResult{}, err
	}

	// A backgrounded command returns at once. It is not tied to the turn's
	// context — that is the whole point of it — and it is tied to dmcode, which
	// kills what it started on the way out.
	if in.Background {
		start, err := startBackground(in.Command, dir, backgroundTimeout(in.TimeoutS))
		if err != nil {
			return runCommandResult{}, err
		}
		return runCommandResult{
			Handle:  start.Handle,
			Status:  start.Status,
			Command: start.Command,
			Seconds: start.Seconds,
		}, nil
	}

	parentCtx := context.Background()
	if ctx != nil {
		parentCtx = ctx
	}
	cmdCtx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	// The command runs inside commandEffect rather than directly, so the tree is
	// compared either side of it and anything it changed reaches the tally. This
	// is the only instrument that could change the workspace without saying so,
	// and before it the panel reported what it was told rather than what
	// happened — which for `sed -i` is nothing at all.
	cmd, sbStatus := shellCommandWithStatus(cmdCtx, in.Command, dir)
	out, err := commandEffect(Root(), func() ([]byte, error) {
		return collectOutput(cmd)
	})
	result := runCommandResult{Output: truncate(string(out), 20000)}
	if note := sbStatus.Note(); note != "" {
		result.Output += "\n" + note
	}
	if cmdCtx.Err() != nil {
		if parentCtx.Err() != nil {
			result.Output += "\n[command cancelled by user]"
			return result, nil
		}
		result.Output += fmt.Sprintf("\n[command timed out after %s]", timeout)
		return result, nil
	}
	if err != nil {
		result.Output += fmt.Sprintf("\n[command failed: %v]", err)
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			result.ExitCode = ee.ExitCode()
		}
	}
	// A command can echo anything it can read, including the provider key in
	// the environment or in a file it printed. Redaction here covers a direct
	// call and background output alike; the audit wrapper applies the same
	// pass to every other tool's result.
	result.Output = redact.Text(result.Output)
	return result, nil
}

type moveFileArgs struct {
	Source      string `json:"source" jsonschema:"The file to move, relative to the workspace root."`
	Destination string `json:"destination" jsonschema:"Where it should end up, relative to the workspace root. It must not already exist — to replace a file, delete it first."`
}
type moveFileResult struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// moveFile renames a file within the workspace.
//
// It exists because the only route that worked before was `mv` through
// run_command, which the shell watcher can only mark as "changed somewhere" —
// the tally knew a file moved but not that it *moved*, and ctrl+z had nothing
// to take back. As a tool of its own the move records its two facts, the
// source's removal and the destination's appearance, and the undo journal can
// invert it with a rename back.
//
// The destination is refused when it already exists: a move that silently
// replaced a file would destroy content the agent may never have read, and the
// explicit sequence delete-then-move is the honest way to say "replace".
func moveFile(ctx agent.Context, in moveFileArgs) (moveFileResult, error) {
	src, err := resolve(in.Source)
	if err != nil {
		return moveFileResult{}, err
	}
	dst, err := resolve(in.Destination)
	if err != nil {
		return moveFileResult{}, err
	}
	if err := withinRootAfterLinks(src); err != nil {
		return moveFileResult{}, err
	}
	// The destination may not exist yet, so the symlink re-check runs on the
	// deepest ancestor that does, and again after MkdirAll — the same dance
	// write_file does, so a link hiding inside the new path cannot carry the
	// file out of the workspace.
	if dir := filepath.Dir(dst); dir != "." && dir != "" {
		if err := withinRootAfterLinks(existingAncestor(dir)); err != nil {
			return moveFileResult{}, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return moveFileResult{}, err
		}
		if err := withinRootAfterLinks(dir); err != nil {
			return moveFileResult{}, err
		}
	}

	info, err := os.Stat(src)
	if err != nil {
		return moveFileResult{}, err
	}
	if info.IsDir() {
		return moveFileResult{}, fmt.Errorf("%s is a folder; move_file moves files", in.Source)
	}
	if _, err := os.Stat(dst); err == nil {
		return moveFileResult{}, fmt.Errorf("%s already exists; refusing to overwrite it — delete it first if that is what is meant", in.Destination)
	}

	before, _ := readIfExists(src)
	if err := os.Rename(src, dst); err != nil {
		// A rename fails across volumes (different drive letters on Windows).
		// Copy then delete is the fallback that keeps the move working there;
		// the tally and the journal see the same before/after either way.
		if cpErr := copyFile(src, dst); cpErr != nil {
			return moveFileResult{}, fmt.Errorf("move failed: %v (copy+delete also failed: %v)", err, cpErr)
		}
		if rmErr := os.Remove(src); rmErr != nil {
			return moveFileResult{}, fmt.Errorf("moved %s to %s but could not remove the original: %v", src, dst, rmErr)
		}
	}
	recordChange(src, before, "")
	recordChange(dst, "", before)
	pushUndo(undoEntry{kind: undoMove, path: src, before: before, dest: dst})
	return moveFileResult{From: src, To: dst}, nil
}

// copyFile copies one file to another, creating the destination's directory.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

type deleteFileArgs struct {
	Path string `json:"path" jsonschema:"The file to delete, relative to the workspace root. One file, not a folder."`
}
type deleteFileResult struct {
	Removed string `json:"removed"`
}

// deleteFile removes one file from the workspace.
//
// Like move_file it is a dedicated operation rather than `rm` through the
// shell, for the same two reasons: the tally can record exactly what left (the
// whole content, against the session baseline) instead of a touched flag, and
// the undo journal can bring it back. A folder is refused — deleting a tree
// through a tool that says "one file" is how a user loses a directory in a
// single line of history.
func deleteFile(ctx agent.Context, in deleteFileArgs) (deleteFileResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return deleteFileResult{}, err
	}
	if err := withinRootAfterLinks(path); err != nil {
		return deleteFileResult{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return deleteFileResult{}, err
	}
	if info.IsDir() {
		return deleteFileResult{}, fmt.Errorf("%s is a folder; delete_file deletes files", in.Path)
	}
	before, _ := readIfExists(path)
	if err := os.Remove(path); err != nil {
		return deleteFileResult{}, err
	}
	recordChange(path, before, "")
	pushUndo(undoEntry{kind: undoDelete, path: path, before: before})
	return deleteFileResult{Removed: path}, nil
}

// pagingNote is the part of the contract every walk-based tool shares, kept in
// one place because it has to be said the same way in each description.
//
// The sentence that matters is the last one. A result that reports truncation
// while offering no offset to continue from is the shape that produces a stuck
// agent: there is nothing to do but call again, and calling again returns the
// same truncation.
const pagingNote = "Results are paginated: pass offset to continue where next_offset points, " +
	"and limit to choose a page size (default 200, max 2000). " +
	"When truncated is true, read the next page instead of repeating the same call."

func MakeTools() ([]tool.Tool, error) {
	readFileTool, err := functiontool.New(functiontool.Config{
		Name:        "read_file",
		Description: "Reads a file. offset_line is the number of the first line to return (counting from one) and limit_lines caps how many lines come back. The result carries start_line — the number of the first line you got — and next_offset, the offset_line to pass for the page after this one, so you never have to count lines yourself. A single page is capped at 256 KB. Returns content, total line count, whether it was truncated and a hash of the whole file; pass that hash as expected_hash to edit_file or write_file so a concurrent change is refused instead of overwritten.",
	}, readFile)
	if err != nil {
		return nil, err
	}
	writeFileTool, err := functiontool.New(functiontool.Config{
		Name:        "write_file",
		Description: "Creates or overwrites a file with the given content. Creates parent directories. Writes nothing when the content already matches. Pass the hash from read_file as expected_hash to refuse the write if the file changed since you read it.",
	}, writeFile)
	if err != nil {
		return nil, err
	}
	editFileTool, err := functiontool.New(functiontool.Config{
		Name:        "edit_file",
		Description: "Replaces old_string with new_string in a file. old_string must be unique unless replace_all is true; otherwise returns an error. If the exact text is absent, a whitespace-tolerant match is tried: indentation and spacing differences are ignored and new_string adopts the file's indentation. Pass the hash from read_file as expected_hash to refuse the edit if the file changed since you read it.",
	}, editFile)
	if err != nil {
		return nil, err
	}
	listDirTool, err := functiontool.New(functiontool.Config{
		Name:        "list_dir",
		Description: pagingNote + "Lists one directory, subdirectories first. Directories are written with a trailing '/'. Dotfiles are listed; the .git, .idea, .vscode, node_modules and vendor directories are skipped. Set recursive=true to walk the whole tree and return file paths instead.",
	}, listDir)
	if err != nil {
		return nil, err
	}
	grepTool, err := functiontool.New(functiontool.Config{
		Name:        "grep",
		Description: pagingNote + "Regex search across files under path (default cwd). Optional filename glob filter like '*.go'. Set context_lines to also get the lines around each match, which is usually what you want instead of a bare line number. Returns path:line: match, with path-line- for context lines.",
	}, grep)
	if err != nil {
		return nil, err
	}
	globTool2, err := functiontool.New(functiontool.Config{
		Name:        "glob",
		Description: pagingNote + "Lists files matching a shell glob pattern like 'src/*.go' or '*.md'. Supports ** for a recursive match.",
	}, glob)
	if err != nil {
		return nil, err
	}
	runCommandTool, err := functiontool.New(functiontool.Config{
		Name: "run_command",
		Description: "Runs a shell command and returns combined stdout/stderr (truncated). Timeout in seconds, default 60, capped at 600. work_dir runs it in a subdirectory of the workspace instead of the root. " +
			"Set background=true to start it and return at once with a handle instead of waiting — that is what to do for a build or a test suite that takes longer than a minute, and command_output then tells you what it printed and whether it has finished. " +
			"Unless a sandbox profile is active (--sandbox), the shell is not a sandbox: it can reach anything the user can, so a short list of catastrophic commands is refused outright - a recursive delete of a root directory, a format, a raw write to a device, a force push, a forced clean, a hard reset. A refusal says what to use instead. When a profile is active, the result says when this machine could not enforce it.",
	}, runCommand)
	if err != nil {
		return nil, err
	}
	commandOutputTool, err := functiontool.New(functiontool.Config{
		Name:        "command_output",
		Description: "Asks about a command that run_command started in the background. Pass the handle it gave you, like \"cmd-1\". The answer says whether the command is still running or has finished, and what it has printed — which is where a build's failure is. The output is the tail: a long build prints thousands of lines, and the end is the part worth reading.",
	}, commandOutput)
	if err != nil {
		return nil, err
	}
	moveFileTool, err := functiontool.New(functiontool.Config{
		Name:        "move_file",
		Description: "Moves a file to a new path inside the workspace, creating parent directories. Refuses to overwrite an existing destination. Counted in the session's changes and undone by ctrl+z.",
	}, moveFile)
	if err != nil {
		return nil, err
	}
	deleteFileTool, err := functiontool.New(functiontool.Config{
		Name:        "delete_file",
		Description: "Deletes one file. Counted in the session's changes and undone by ctrl+z.",
	}, deleteFile)
	if err != nil {
		return nil, err
	}
	projectMapTool, err := makeProjectMapTool()
	if err != nil {
		return nil, err
	}
	webSearchTool, err := MakeWebSearchTool()
	if err != nil {
		return nil, err
	}
	fetchURLTool, err := MakeFetchURLTool()
	if err != nil {
		return nil, err
	}
	readFilesTool, err := makeReadFilesTool()
	if err != nil {
		return nil, err
	}
	applyPatchTool, err := makeApplyPatchTool()
	if err != nil {
		return nil, err
	}
	gitStatusTool, err := makeGitStatusTool()
	if err != nil {
		return nil, err
	}
	gitDiffTool, err := makeGitDiffTool()
	if err != nil {
		return nil, err
	}
	ragIndexTool, err := makeRAGIndexTool()
	if err != nil {
		return nil, err
	}
	ragSearchTool, err := makeRAGSearchTool()
	if err != nil {
		return nil, err
	}
	// The plan tools live in their own package but belong to the same set: the
	// agent publishes a plan through them and the user reads it with /todo, so
	// one without the other would show a user a plan the agent cannot keep.
	todoTools, err := todo.Default.MakeTools()
	if err != nil {
		return nil, err
	}
	// The language server instruments. They are part of the set whether or not
	// a server is installed: a tool that says "no server for .rb, here is what
	// it knows" is one turn spent learning something true, while a tool that
	// is absent is a capability the model cannot even ask about. The three are
	// read-only — they start a process, but that process only reads the tree.
	lspDiagnosticsTool, err := functiontool.New(functiontool.Config{
		Name: "lsp_diagnostics",
		Description: "Asks the language server for the errors, warnings and hints in one file, worst first, as `path:line:column: severity: message`. " +
			"Use it after a change instead of a whole build when one file is in question. A clean answer is only a clean answer when `settled` is true; " +
			"if the server is still indexing, the result says so and you should ask again rather than conclude the file is fine. " +
			"A file whose language has no server configured is reported as such — run the project's own build then.",
	}, lspDiagnostics)
	if err != nil {
		return nil, err
	}
	lspDefinitionTool, err := functiontool.New(functiontool.Config{
		Name: "lsp_definition",
		Description: "Finds where the symbol at path:line:column is declared, as `file:line:column` plus the declaration's own source line. " +
			"Lines and columns count from 1. Cheaper and more precise than grepping for the name when several files declare something similar.",
	}, lspDefinition)
	if err != nil {
		return nil, err
	}
	lspReferencesTool, err := functiontool.New(functiontool.Config{
		Name: "lsp_references",
		Description: "Lists every place the symbol at path:line:column is used, as `file:line:column` lines, so you can see what a change would break before making it. " +
			"Lines and columns count from 1. Set include_declaration to list the declaration among them; by default it is not, because the declaration is where the symbol is and the question is who else names it.",
	}, lspReferences)
	if err != nil {
		return nil, err
	}
	verifyToolDef, err := functiontool.New(functiontool.Config{
		Name: "verify",
		Description: "Runs the project's own checks (detected from go.mod, package.json, Cargo.toml, pytest, Makefile) or one command you name, " +
			"and returns structured results: passed/failed, exit code, duration and an error excerpt for each. A code change without a verify run is not a finished change. " +
			"Leave command empty first; the project's detected checks are what the user considers green.",
	}, verifyTool)
	if err != nil {
		return nil, err
	}
	out := []tool.Tool{
		readFileTool, writeFileTool, editFileTool, listDirTool,
		grepTool, globTool2, runCommandTool, verifyToolDef, commandOutputTool, moveFileTool, deleteFileTool,
		webSearchTool, fetchURLTool, projectMapTool,
		readFilesTool, applyPatchTool, gitStatusTool, gitDiffTool,
		ragIndexTool, ragSearchTool,
		lspDiagnosticsTool, lspDefinitionTool, lspReferencesTool,
	}
	return append(out, todoTools...), nil
}

// readOnlyNames are the tools a planning turn may use. run_command is absent on
// purpose: a shell can write a file through >, Out-File, tee or touch, so
// "read-only" cannot be enforced from the prompt alone and the tool is withheld
// instead of trusted. move_file and delete_file are absent for the same reason
// at their own scale: they change the tree by name.
//
// The plan tools are here for the same reason they are in the full set: a plan
// is a document, not an edit. Withholding them from plan mode would leave the
// mode whose entire output is a plan unable to publish one.
//
// web_search and fetch_url are the two instruments that reach past the
// workspace boundary on purpose — a search engine, a page it found — and both
// only ever read, so they belong in a planning turn too.
//
// command_output is here for the same reason: it reads what a command printed
// and starts nothing. A build that was started in act mode can still be
// asked about in plan mode, which is the moment the plan is written from
// what the build said.
var readOnlyNames = map[string]bool{
	"read_file":   true,
	"read_files":  true,
	"list_dir":    true,
	"project_map": true,
	"grep":        true,
	"glob":        true,
	// The language server questions read the tree through a server process
	// that cannot write it, and a planning turn is exactly when "what does the
	// type checker say about this file" is worth asking without an edit.
	"lsp_diagnostics": true,
	"lsp_definition":  true,
	"lsp_references":  true,
	"web_search":      true,
	"fetch_url":       true,
	"git_status":      true,
	"git_diff":        true,
	"rag_index":       true,
	"rag_search":      true,
	"todo_write":      true,
	"todo_set":        true,
	"todo_read":       true,
	"command_output":  true,
}

// MakeReadOnlyTools returns the subset MakeTools builds that only inspects the
// workspace. The functions themselves are the same ones MakeTools uses, so the
// plan mode is the same agent with less reach — not a different implementation
// that could drift from the real one.
func MakeReadOnlyTools() ([]tool.Tool, error) {
	all, err := MakeTools()
	if err != nil {
		return nil, err
	}
	out := make([]tool.Tool, 0, len(readOnlyNames))
	for _, t := range all {
		if readOnlyNames[t.Name()] {
			out = append(out, t)
		}
	}
	return out, nil
}

// ToolNames lists the names of ts, in order, for the sidebar and the plan check.
func ToolNames(ts []tool.Tool) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Name())
	}
	return out
}

// truncate shortens s to at most n bytes, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
