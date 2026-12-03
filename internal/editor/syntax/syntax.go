package syntax

import (
	"path/filepath"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// HighlightedLine contains a lipgloss style for each rune of the line.
type HighlightedLine []lipgloss.Style

// Highlighter provides syntax highlighting using chroma lexers and styles.
type Highlighter struct {
	mu         sync.RWMutex
	styleName  string
	style      *chroma.Style
	styleCache map[chroma.TokenType]lipgloss.Style
}

// New builds a Highlighter for the named chroma style. An unknown name falls
// back to monokai.
//
// There is deliberately no package-level "default" highlighter: the editor
// owns its Highlighter (see editor.Model.syn), because SetDefault used to be
// called from the Update loop while rendering goroutines read it — a global
// mutable that the project rules forbid and that -race would flag the moment
// the config hot-reload landed on another path.
func New(styleName string) *Highlighter {
	s := styles.Get(styleName)
	if s == nil {
		s = styles.Get("monokai")
		styleName = "monokai"
	}
	h := &Highlighter{
		styleName:  styleName,
		style:      s,
		styleCache: make(map[chroma.TokenType]lipgloss.Style),
	}
	return h
}

func (h *Highlighter) getStyle(tt chroma.TokenType) lipgloss.Style {
	h.mu.RLock()
	st, ok := h.styleCache[tt]
	h.mu.RUnlock()
	if ok {
		return st
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.styleCache[tt]; ok {
		return st
	}

	entry := h.style.Get(tt)
	res := lipgloss.NewStyle()
	if entry.Colour.IsSet() {
		res = res.Foreground(lipgloss.Color(entry.Colour.String()))
	}
	if entry.Bold == chroma.Yes {
		res = res.Bold(true)
	}
	if entry.Italic == chroma.Yes {
		res = res.Italic(true)
	}
	if entry.Underline == chroma.Yes {
		res = res.Underline(true)
	}

	h.styleCache[tt] = res
	return res
}

// HighlightCode tokenizes text with the lexer for filename and renders it as
// styled rows, one per source line. decorate, when not nil, restyles every
// segment — the transcript's diff view adds its own background this way
// without losing the theme's colours. Empty input comes back as one empty
// row; the input's trailing newline does not produce one.
func (h *Highlighter) HighlightCode(filename, text string, decorate func(lipgloss.Style) lipgloss.Style) []string {
	return h.highlight(matchLexer(filename, text), text, decorate)
}

// HighlightLang tokenizes text with the lexer for a language tag — the word a
// Markdown fence carries ("go", "python", "json") — rather than a filename.
// lexers.Get accepts an alias, a name or an extension, so "go" and "main.go"
// land on the same lexer. A tag nobody knows is analysed from the text, and
// plain text is the last answer, so a fence naming a language dmcode has no
// lexer for still renders its code.
func (h *Highlighter) HighlightLang(lang, text string, decorate func(lipgloss.Style) lipgloss.Style) []string {
	var lexer chroma.Lexer
	if lang != "" {
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	return h.highlight(lexer, text, decorate)
}

// matchLexer picks a lexer from a filename, falling back to what the text looks
// like and then to plain text.
func matchLexer(filename, text string) chroma.Lexer {
	lexer := lexers.Match(filename)
	if lexer == nil {
		lexer = lexers.Match(filepath.Base(filename))
	}
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	return lexer
}

func (h *Highlighter) highlight(lexer chroma.Lexer, text string, decorate func(lipgloss.Style) lipgloss.Style) []string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return []string{""}
	}
	iterator, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		return nil
	}
	rows := []strings.Builder{{}}
	for _, token := range iterator.Tokens() {
		st := h.getStyle(token.Type)
		if decorate != nil {
			st = decorate(st)
		}
		segs := strings.Split(token.Value, "\n")
		for i, seg := range segs {
			if i > 0 {
				rows = append(rows, strings.Builder{})
			}
			rows[len(rows)-1].WriteString(st.Render(seg))
		}
	}
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].String()
	}
	return out
}

// Lang returns the short language tag for a filename (chroma's first alias,
// e.g. "go", "php", "python"), or "" when the file type is unknown/plain
// text. Used for the status-bar language indicator and DAP auto-detection.
func Lang(filename string) string {
	lexer := lexers.Match(filename)
	if lexer == nil {
		return ""
	}
	lexer = chroma.Coalesce(lexer)
	cfg := lexer.Config()
	if len(cfg.Aliases) > 0 {
		return cfg.Aliases[0]
	}
	return cfg.Name
}

// HighlightBuffer tokenizes full buffer text and returns a slice of styles per rune for each line.
// CommentTokens returns the line-comment prefix/suffix for a file based on the
// chroma lexer that would highlight it. For simple line comments suffix is
// ""; for block-style markers like CSS /* */ both are set. An empty prefix
// signals that the file type has no supported comment syntax.
func CommentTokens(filename, text string) (prefix, suffix string) {
	lexer := lexers.Match(filename)
	if lexer == nil {
		lexer = lexers.Match(filepath.Base(filename))
	}
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)
	name := lexer.Config().Name
	if t, ok := commentTable[name]; ok {
		return t[0], t[1]
	}
	return "", ""
}

// [2]string{prefix, suffix}
var commentTable = map[string][2]string{
	"Go":           {"//", ""},
	"C":            {"//", ""},
	"C++":          {"//", ""},
	"C#":           {"//", ""},
	"Java":         {"//", ""},
	"JavaScript":   {"//", ""},
	"TypeScript":   {"//", ""},
	"Rust":         {"//", ""},
	"Swift":        {"//", ""},
	"Kotlin":       {"//", ""},
	"Dart":         {"//", ""},
	"Zig":          {"//", ""},
	"PHP":          {"//", ""},
	"Scala":        {"//", ""},
	"Groovy":       {"//", ""},
	"GDScript3":    {"//", ""},
	"Nim":          {"#", ""},
	"Python":       {"#", ""},
	"Ruby":         {"#", ""},
	"Perl":         {"#", ""},
	"Lua":          {"#", ""},
	"Bash":         {"#", ""},
	"Shell":        {"#", ""},
	"YAML":         {"#", ""},
	"TOML":         {"#", ""},
	"Makefile":     {"#", ""},
	"Docker":       {"#", ""},
	"R":            {"#", ""},
	"Julia":        {"#", ""},
	"Elixir":       {"#", ""},
	"PowerShell":   {"#", ""},
	"Haskell":      {"--", ""},
	"Erlang":       {"%", ""},
	"TeX":          {"%", ""},
	"LaTeX":        {"%", ""},
	"VB.net":       {"'", ""},
	"MySQL":        {"--", ""},
	"SQL":          {"--", ""},
	"CSS":          {"/*", "*/"},
	"SCSS":         {"//", ""},
	"HTML":         {"<!--", "-->"},
	"XML":          {"<!--", "-->"},
	"markdown":     {"<!--", "-->"},
	"vue":          {"<!--", "-->"},
	"Svelte":       {"<!--", "-->"},
	"ObjectPascal": {"{", "}"},
	"Clojure":      {";", ""},
	"Common Lisp":  {";", ""},
	"Scheme":       {";", ""},
}

// HighlightBuffer tokenizes full buffer text and returns a slice of styles per rune for each line.
func (h *Highlighter) HighlightBuffer(filename, text string) []HighlightedLine {
	lexer := lexers.Match(filename)
	if lexer == nil {
		lexer = lexers.Match(filepath.Base(filename))
	}
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)

	iterator, err := lexer.Tokenise(nil, text)
	if err != nil {
		return nil
	}

	var result []HighlightedLine
	var curLine HighlightedLine

	for _, token := range iterator.Tokens() {
		st := h.getStyle(token.Type)
		val := token.Value

		lines := strings.Split(val, "\n")
		for i, segment := range lines {
			if i > 0 {
				result = append(result, curLine)
				curLine = HighlightedLine{}
			}
			runes := []rune(segment)
			for range runes {
				curLine = append(curLine, st)
			}
		}
	}
	result = append(result, curLine)
	return result
}
