package tools

// lsp.go — the language server as an instrument.
//
// The editor has had a language server for a while: internal/editor/lsp opens a
// document, streams changes and receives diagnostics, so a tab shows a squiggle
// where the compiler will complain. None of that reached the agent, and the
// agent's way to learn the same thing was to run `go build` through the shell —
// slower, coarser (a build stops at the first broken package) and blind to
// everything that is not a compile error.
//
// These three tools close that gap. They answer in `path:line:column: text`,
// which is the same shape a citation takes, so a diagnostic the agent repeats
// in its reply is a line the user can click and open.
//
// Two rules are deliberate:
//
//   - **Every line number crossing this boundary is converted.** LSP counts
//     lines and columns from zero, every editor, every compiler and every
//     human counts from one. A tool that hands the model a zero-based line and
//     a description that says "the line" is a tool that sends it one line too
//     high, every time, and the model has no way to notice.
//   - **"Clean" and "did not answer" are different answers.** A server that has
//     not finished type-checking has published nothing; saying "no problems"
//     then is a lie the model will build on. `settled` carries that difference
//     to the result.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"

	"github.com/dedomorozoff/dmcode/internal/editor/lsp"
	"github.com/dedomorozoff/dmcode/internal/lspmgr"
)

const (
	// lspQueryBudget is how long an explicit tool call waits for an answer.
	// A cold gopls indexes the module before it can say anything, which is
	// seconds, not milliseconds; the call runs off the event loop and the turn
	// can still be cancelled, so the cap is the point where a hung server
	// becomes an error rather than a wait nobody can end.
	lspQueryBudget = 30 * time.Second
	// lspWriteBudget is how long a write waits for diagnostics it did not ask
	// for. Short enough that a write is still a write; a server that is not
	// warm yet is skipped entirely rather than waited on.
	lspWriteBudget = 700 * time.Millisecond
	// lspMaxLines caps one answer. A file with four hundred errors is a file
	// with one error and a cascade; five lines name the cause, and the count
	// says how many more there are.
	lspMaxLines = 20
	// lspMaxWriteLines is the cap on the note a write carries. It is smaller
	// because the note is an aside to a result the model asked for.
	lspMaxWriteLines = 5
)

// lspEnabled is the switch for diagnostics a *write* collects on its own.
//
// Off by default: it makes a write cost up to 700 ms on a warm server, and a
// tool whose cost depends on something the user did not ask for should be
// something they turned on. The explicit tools are unaffected — asking is
// asking.
func lspEnabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("DMCODE_LSP")))
	return v == "1" || v == "true" || v == "on"
}

// severityName renders an LSP severity as a word the model can weigh.
func severityName(n int) string {
	switch n {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "info"
	case 4:
		return "hint"
	}
	return "problem"
}

// relPath is the path a user reads: relative to the workspace when it is inside
// it, absolute otherwise. The relative form is also what makes the line a
// citation — `internal/ui/ui.go:412` is clickable, a long absolute path mostly
// is not.
func relPath(p string) string {
	if root := Root(); root != "" {
		if rel, err := filepath.Rel(root, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return p
}

// diagLines renders diagnostics as one line each, one-based, worst first.
func diagLines(path string, diags []lsp.Diagnostic, max int) (lines []string, more int) {
	sorted := append([]lsp.Diagnostic(nil), diags...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Severity != sorted[j].Severity {
			return sorted[i].Severity < sorted[j].Severity
		}
		if sorted[i].Line != sorted[j].Line {
			return sorted[i].Line < sorted[j].Line
		}
		return sorted[i].Col < sorted[j].Col
	})
	rel := relPath(path)
	for i, d := range sorted {
		if i >= max {
			return lines, len(sorted) - max
		}
		msg := strings.ReplaceAll(strings.TrimSpace(d.Message), "\n", " ")
		line := fmt.Sprintf("%s:%d:%d: %s: %s", rel, d.Line+1, d.Col+1, severityName(d.Severity), msg)
		if d.Source != "" {
			line += " (" + d.Source + ")"
		}
		lines = append(lines, line)
	}
	return lines, 0
}

// lspDiagnosticsArgs names one file. There is no severity filter and no
// "include hints" switch: a tool with four switches is four shapes the model
// can get wrong, and the useful default is everything, worst first.
type lspDiagnosticsArgs struct {
	Path string `json:"path" jsonschema:"The file to check, relative to the workspace root."`
}

type lspDiagnosticsResult struct {
	Path    string `json:"path"`
	Count   int    `json:"count"`
	Errors  int    `json:"errors"`
	Text    string `json:"diagnostics"`
	Settled bool   `json:"settled"`
}

// lspDiagnostics asks the language server what is wrong with one file.
func lspDiagnostics(ctx agent.Context, in lspDiagnosticsArgs) (lspDiagnosticsResult, error) {
	return lspDiagnosticsCtx(ctx, in)
}

func lspDiagnosticsCtx(ctx context.Context, in lspDiagnosticsArgs) (lspDiagnosticsResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return lspDiagnosticsResult{}, err
	}
	if _, err := os.Stat(path); err != nil {
		return lspDiagnosticsResult{}, fmt.Errorf("%s: %w", in.Path, err)
	}
	diags, settled, err := lspmgr.Diagnostics(ctx, path, lspQueryBudget)
	if err != nil {
		return lspDiagnosticsResult{}, lspErr(path, err)
	}
	lines, more := diagLines(path, diags, lspMaxLines)
	errors := 0
	for _, d := range diags {
		if d.Severity == 1 {
			errors++
		}
	}
	res := lspDiagnosticsResult{Path: relPath(path), Count: len(diags), Errors: errors, Settled: settled}
	switch {
	case len(diags) == 0 && settled:
		res.Text = "no problems reported"
	case len(diags) == 0:
		// Not the same answer as clean, and saying so is the whole point: a
		// model told "clean" by a server that never spoke would stop looking.
		res.Text = "the language server has not finished with this file yet, so nothing can be concluded; ask again in a moment"
	default:
		res.Text = strings.Join(lines, "\n")
		if more > 0 {
			res.Text += fmt.Sprintf("\n… and %d more", more)
		}
		if !settled {
			res.Text += "\n(the server may still be working; this list can grow)"
		}
	}
	return res, nil
}

// lspErr turns a manager error into something the model can act on: no server
// for the extension, a binary that is not installed, and a turn that ran out of
// patience are three different next moves.
func lspErr(path string, err error) error {
	if strings.Contains(err.Error(), "no language server is configured") {
		return fmt.Errorf("%s: %w", relPath(path), err)
	}
	if strings.Contains(err.Error(), "executable file not found") {
		return fmt.Errorf("%w — install it, or use run_command with the project's own build or type-check", err)
	}
	if strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		return fmt.Errorf("the language server did not answer in time; it may still be indexing this module, try once more later")
	}
	return err
}

// lspPositionArgs names a place. line and column are one-based because that is
// what a reader sees and what the reply will quote back; the conversion to the
// protocol's zero-based pair happens here, once.
type lspPositionArgs struct {
	Path   string `json:"path" jsonschema:"The file to ask about, relative to the workspace root."`
	Line   int    `json:"line" jsonschema:"The line number, counting from 1 as an editor shows it."`
	Column int    `json:"column,omitempty" jsonschema:"The column, counting from 1. Omit it to mean the start of the line."`
	// IncludeDeclaration is for references only; a definition does not have one.
	IncludeDeclaration bool `json:"include_declaration,omitempty" jsonschema:"For references: also list the place the symbol is declared, not just the places it is used."`
}

type lspLocationResult struct {
	Found    bool   `json:"found"`
	Location string `json:"location,omitempty"`
	Source   string `json:"source,omitempty"`
	Text     string `json:"text,omitempty"`
}

// lspDefinition answers where the symbol at a position is declared, with the
// declaration's own line so the model does not need a second read.
func lspDefinition(ctx agent.Context, in lspPositionArgs) (lspLocationResult, error) {
	return lspDefinitionCtx(ctx, in)
}

func lspDefinitionCtx(ctx context.Context, in lspPositionArgs) (lspLocationResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return lspLocationResult{}, err
	}
	line := in.Line
	if line < 1 {
		return lspLocationResult{}, fmt.Errorf("line counts from 1; %d is not a line", line)
	}
	col := in.Column
	if col < 1 {
		col = 1
	}
	loc, err := lspmgr.Definition(ctx, path, line-1, col-1, lspQueryBudget)
	if err != nil {
		return lspLocationResult{}, lspErr(path, err)
	}
	if loc == nil {
		return lspLocationResult{Found: false, Text: "no definition found at that position"}, nil
	}
	return locationResult(loc), nil
}

func locationResult(loc *lsp.Location) lspLocationResult {
	rel := relPath(loc.Path)
	res := lspLocationResult{
		Found:    true,
		Location: fmt.Sprintf("%s:%d:%d", rel, loc.Line+1, loc.Col+1),
	}
	if text, err := readLine(loc.Path, loc.Line); err == nil {
		res.Source = text
	}
	return res
}

// readLine returns one line of a file, trimmed, for a result to quote.
func readLine(path string, zeroBased int) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	if zeroBased < 0 || zeroBased >= len(lines) {
		return "", fmt.Errorf("line %d is past the end", zeroBased+1)
	}
	return strings.TrimSpace(lines[zeroBased]), nil
}

type lspReferencesResult struct {
	Count     int    `json:"count"`
	Locations string `json:"locations,omitempty"`
	Text      string `json:"text,omitempty"`
}

// lspReferences asks where a symbol is used.
func lspReferences(ctx agent.Context, in lspPositionArgs) (lspReferencesResult, error) {
	return lspReferencesCtx(ctx, in)
}

func lspReferencesCtx(ctx context.Context, in lspPositionArgs) (lspReferencesResult, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return lspReferencesResult{}, err
	}
	line := in.Line
	if line < 1 {
		return lspReferencesResult{}, fmt.Errorf("line counts from 1; %d is not a line", line)
	}
	col := in.Column
	if col < 1 {
		col = 1
	}
	locs, err := lspmgr.References(ctx, path, line-1, col-1, in.IncludeDeclaration, lspQueryBudget)
	if err != nil {
		return lspReferencesResult{}, lspErr(path, err)
	}
	if len(locs) == 0 {
		return lspReferencesResult{Text: "no references found at that position"}, nil
	}
	lines := make([]string, 0, len(locs))
	for i, loc := range locs {
		if i >= lspMaxLines {
			lines = append(lines, fmt.Sprintf("… and %d more", len(locs)-lspMaxLines))
			break
		}
		lines = append(lines, fmt.Sprintf("%s:%d:%d", relPath(loc.Path), loc.Line+1, loc.Col+1))
	}
	return lspReferencesResult{Count: len(locs), Locations: strings.Join(lines, "\n")}, nil
}

// lspNote is the diagnostics a write carries, or "" when there is nothing to
// say.
//
// It never starts a server: a write that spends a second loading a module graph
// is a write that froze the turn, and the first write of a session is exactly
// when no server is warm. It also never makes a write fail — a server that is
// broken, busy or absent costs the note, not the edit.
func lspNote(ctx context.Context, paths ...string) string {
	if !lspEnabled() {
		return ""
	}
	var lines []string
	for _, p := range paths {
		diags, _ := lspmgr.Warm(ctx, p, lspWriteBudget)
		if len(diags) == 0 {
			continue
		}
		got, more := diagLines(p, diags, lspMaxWriteLines)
		lines = append(lines, got...)
		if more > 0 {
			lines = append(lines, fmt.Sprintf("… and %d more in %s", more, relPath(p)))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "the language server now reports:\n" + strings.Join(lines, "\n")
}
