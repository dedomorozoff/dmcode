package ui

// atfiles.go — completing `@path` in the prompt.
//
// The mention is the same idea a command file already has: `@` followed by a
// path means that file. A command's `@path` is expanded into the prompt text;
// a typed one is not, and deliberately so — a whole file inlined behind one
// keystroke spends context nobody counted, and the agent has read_file to page
// through what it actually needs. So this is a picker, not a substitution: the
// path is typed for the user, and the turn carries a name the model can open.
//
// Four decisions:
//
//   - The list is the workspace's own walk (tools.WorkspaceFiles), not a second
//     one. A picker built from its own walk offers paths the boundary refuses.
//   - The walk runs once per folder, on a goroutine, and the list is filtered in
//     memory. Walking the tree on the keystroke that typed `@` freezes the
//     interface on exactly that keystroke — and a mention's list is drawn from
//     the same set for the rest of the session, because a file created mid-turn
//     can be typed by hand.
//   - Only the last token of the input can be completed. The token has to end
//     the text, which is where typing happens; offering rows for a mention in
//     the middle of a sentence would rewrite a word the cursor is not on.
//   - Enter completes, it does not send. `@` is a path with a dialog, and a
//     dialog row that sent the prompt would send it before the user finished
//     naming the file.

import (
	"sort"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// atMaxFiles bounds the walk. A completion list of two hundred thousand rows is
// not a list, and the filter runs over this slice on every keystroke.
const atMaxFiles = 20000

// atMaxRows is how many files are offered at once, the same bound the /model
// list uses: enough to see that the filter is working, few enough that the
// highlighted row stays the likely one.
const atMaxRows = 8

// atFilesMsg carries the workspace's file list back to the interface.
type atFilesMsg struct {
	root  string
	files []string
	err   error
}

// atFilesCmd walks the workspace on a goroutine. The root is recorded so a
// /cd that lands mid-walk cannot fill the list with another folder's files.
func atFilesCmd(root string) tea.Cmd {
	return func() tea.Msg {
		files, err := dmtools.WorkspaceFiles(atMaxFiles)
		return atFilesMsg{root: root, files: files, err: err}
	}
}

// needAtFiles reports whether the picker is waiting on a walk and starts it.
// Called from Update after the input's own update, so a walk begins on the
// keystroke that typed `@` and not one later.
func (m *uiModel) needAtFiles() tea.Cmd {
	if m.atFiles != nil || m.atAsked {
		return nil
	}
	// Only a mention needs the walk. Asking unconditionally would put a disk walk
	// on the batch of every keystroke of every prompt — and, in a test that reads
	// the first command a key returned, it would hide the command the key was
	// actually about.
	if _, _, ok := atToken(m.input.Value()); !ok {
		return nil
	}
	m.atAsked = true
	return atFilesCmd(m.workDir)
}

// handleAtFiles takes the walk's answer, dropping it when the folder changed
// while it was running: a list of the previous folder's files under a `@` in
// the new one is a list of paths that do not exist.
func (m *uiModel) handleAtFiles(msg atFilesMsg) {
	if msg.root != m.workDir {
		return
	}
	if msg.err != nil {
		// A walk that failed says so once, in the transcript, because the
		// alternative is a `@` key that does nothing at all with no reason given.
		m.history = append(m.history, line{kindErr, i18n.T("cannot list files: ") + msg.err.Error()})
		m.historyDirty = true
		return
	}
	m.atFiles = msg.files
	m.updateSuggest()
}

// forgetAtFiles drops the cache, for the one event that invalidates it: the
// workspace boundary moving under /cd.
func (m *uiModel) forgetAtFiles() {
	m.atFiles = nil
	m.atAsked = false
}

// atToken finds the `@` mention that ends text: the fragment after the `@` and
// the byte where the mention starts.
//
// Ending the text is the whole rule. A mention is completed where the user is
// typing, and a `@` in the middle of a sentence is behind the cursor — its
// completion would rewrite a word while the next one is being typed.
func atToken(text string) (frag string, start int, ok bool) {
	if text == "" {
		return "", 0, false
	}
	if i := strings.LastIndexFunc(text, unicode.IsSpace); i >= 0 {
		start = i + 1
	}
	word := text[start:]
	if !strings.HasPrefix(word, "@") {
		return "", 0, false
	}
	frag = word[1:]
	// A second @ means this is not a mention of a file: an address, or a path
	// the user is quoting. Offering the list would replace a word nobody asked
	// to have replaced.
	if strings.Contains(frag, "@") {
		return "", 0, false
	}
	return frag, start, true
}

// rankAtFiles is the `@` list: the files that can still match what was typed,
// best match first.
//
// A full-path prefix ranks above a name prefix, which ranks above a match
// anywhere: "internal/ui" is a user walking the tree, "render" is a user naming
// a file, and a name they half-remember is the case that needs to keep several
// rows alive. A length tie-break settles the rest, so the shorter of two equally
// good matches — the shallower file — is the one under the highlight.
func rankAtFiles(files []string, needle string) []suggestion {
	needle = strings.ToLower(needle)
	type ranked struct {
		row  suggestion
		rank int
	}
	out := make([]ranked, 0, atMaxRows)
	for _, f := range files {
		lower := strings.ToLower(f)
		base := lower
		if i := strings.LastIndex(lower, "/"); i >= 0 {
			base = lower[i+1:]
		}
		rank := -1
		switch {
		case needle == "":
			rank = 0
		case strings.HasPrefix(lower, needle):
			rank = 0
		case strings.HasPrefix(base, needle):
			rank = 1
		case strings.Contains(lower, needle):
			rank = 2
		}
		if rank < 0 {
			continue
		}
		out = append(out, ranked{suggestion{text: "@" + f, at: true}, rank})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		return len(out[i].row.text) < len(out[j].row.text)
	})
	if len(out) > atMaxRows {
		out = out[:atMaxRows]
	}
	rows := make([]suggestion, len(out))
	for i := range out {
		rows[i] = out[i].row
	}
	return rows
}

// completeAt writes the chosen file over the mention at the end of the input.
// The trailing space is deliberate: the path ends the mention, and the next
// word the user types must not be glued onto the file name.
func (m *uiModel) completeAt(path string) {
	v := m.input.Value()
	_, start, ok := atToken(v)
	if !ok {
		return
	}
	m.input.SetValue(v[:start] + path + " ")
	m.input.CursorEnd()
	m.updateSuggest()
}
