package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"google.golang.org/adk/v2/session"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/memsession"
	dmtools "github.com/dedomorozoff/dmcode/internal/tools"
)

// bindJournal points the file journal at this session's checkpoint directory,
// loading what a previous process left there.
//
// It is called wherever the session id changes — start, /new, /sessions — and
// it is what makes a rewind after a restart possible at all: the in-memory
// journal starts as whatever the file holds.
func (m *uiModel) bindJournal() {
	m.syncHooksSession()
	dir := dmtools.JournalDirFor(m.sessionID)
	if dir == "" {
		dmtools.CloseJournal()
		return
	}
	if err := dmtools.OpenJournal(dir); err != nil {
		// A checkpoint directory that cannot be read does not stop the session:
		// the turn still has to work, and the rewind says what it could not do.
		m.statusText = i18n.T("checkpoints are not being saved: ") + err.Error()
	}
}

// sessionApp and sessionUser are the ADK session identity. They are constants
// because dmcode is a single-user local tool: the triple exists to key the
// store, not to model tenancy.
const (
	sessionApp  = "dmcode"
	sessionUser = "user"
)

// sessionSummaryTurns is how many exchanges a switch prints. Enough to place
// the user in the conversation, few enough that the screen is not buried.
const sessionSummaryTurns = 5

// rewindMode is what a rewind takes back.
//
// `ctrl+z` is the fast "both", and stays that. The three modes exist because
// the two halves can be wanted separately: a turn that only talked needs no
// file undo, and a turn whose files were right but whose answer was not is a
// conversation-only rewind — taking the files back too would throw away work
// the user meant to keep.
type rewindMode int

const (
	rewindBoth rewindMode = iota
	rewindChat
	rewindFiles
)

// rewind undoes the last turn: the prompt comes back to the input, the
// transcript loses the exchange, and the model's memory is cut at the same
// place.
//
// The two cuts have to happen together. Truncating only the transcript would
// leave the model answering a question the user can no longer see; truncating
// only the session would leave the user reading a reply that, from the model's
// side, was never produced. The mark recorded when the prompt was sent is what
// keeps them aligned.
func (m *uiModel) rewind() { m.rewindAs(rewindBoth) }

// rewindAs runs one of the three rewinds.
func (m *uiModel) rewindAs(mode rewindMode) {
	if m.busy {
		// A turn in flight is appending to both histories right now. Cutting
		// underneath it would leave the runner and the screen disagreeing about
		// what happened, so the user is asked to stop the turn first.
		m.statusText = i18n.T("wait for the turn to finish before rewinding")
		return
	}
	if mode != rewindFiles {
		// ctrl+z in the chat with no turn to cut is still the undo for a file
		// saved in the editor: the journal holds it and nothing else does, so
		// the rewind goes on to the files half instead of refusing.
		nothingToCut := mode == rewindBoth && len(m.promptMarks) == 0 && dmtools.HasJournal()
		if !nothingToCut && !m.rewindConversation() {
			return
		}
	}
	if mode != rewindChat {
		m.rewindFiles(mode == rewindFiles)
	}
	m.historyDirty = true
	// A picture that came back with the prompt reappears in the pending strip,
	// and the strip needs rows the transcript no longer has. Resized before the
	// viewport is re-synced, or the frame ends up taller than the terminal.
	m.layout()
	m.followVP()
}

// rewindConversation cuts the store and the transcript, returning the prompt to
// the input. It answers false when there was nothing to cut, having already
// said why.
func (m *uiModel) rewindConversation() bool {
	if m.sessions == nil {
		m.statusText = i18n.T("rewind needs a session store, which this session has none of")
		return false
	}
	if len(m.promptMarks) == 0 {
		m.statusText = i18n.T("nothing to rewind to")
		return false
	}

	mark := m.promptMarks[len(m.promptMarks)-1]
	text, ok, err := m.sessions.RewindToLastUserMessage(m.ctx, sessionApp, sessionUser, m.sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			m.statusText = i18n.T("the current session is no longer on disk")
		} else {
			m.statusText = i18n.T("rewind failed: ") + err.Error()
		}
		m.history = append(m.history, line{kindErr, m.statusText})
		m.historyDirty = true
		m.followVP()
		return false
	}
	if !ok {
		// The mark and the store disagree: a prompt was sent that never reached
		// the session. Cutting the transcript alone would be a guess, so both
		// are left alone and the user is told.
		m.statusText = i18n.T("nothing to rewind to")
		m.history = append(m.history, line{kindErr, m.statusText})
		m.historyDirty = true
		m.followVP()
		return false
	}
	// The store is the authority on what the last prompt was: it read the text
	// from the event, which is what the model actually received.
	prompt := text
	if strings.TrimSpace(prompt) == "" {
		prompt = mark.text
	}

	m.promptMarks = m.promptMarks[:len(m.promptMarks)-1]
	// The mark's idx is where the prompt line was appended, so truncating to it
	// removes the prompt and everything the turn produced after it. Anything
	// above — a /new notice, an earlier turn — stays. The previews were appended
	// before the mark, so they go with the prompt that sent them rather than
	// staying on screen describing a turn that no longer exists.
	if mark.idx <= len(m.history) {
		m.history = m.history[:mark.idx]
		// The turn that was just cut took its results with it, and the next
		// turn writes into the indices they left behind.
		m.forgetClipped(mark.idx)
	}
	// The walk into the transcript starts again, because the rows it was counting
	// are not all there any more.
	m.jumpFrom = -1
	// The pictures come back with the prompt. A turn sent as nothing but a
	// screenshot has no text for the store to hand back, so without this the user
	// would find an empty input box and have to go and find the file again.
	if len(mark.images) > 0 {
		// The strip comes back rather than the transcript line: a rewind un-sends
		// the turn, so the pictures return to being undecided, and the strip above
		// the input is where an undecided picture lives. Putting them back into the
		// transcript would show a conversation entry for a turn that no longer
		// happened.
		//
		// They come back with fromInput false: the path is no longer in the input
		// — the prompt went with the rewind — so editing the text must not be able
		// to take them away.
		for _, a := range mark.images {
			m.pending = append(m.pending, pendingImage{Attachment: a})
		}
	}
	m.turnCount--
	// The recall list offered the prompt as something already sent; offering it
	// again straight after an undo would walk the user in circles — on disk as
	// much as in memory, or the prompt would come back at the next start.
	// mark.text, not the store's copy, is what savePrompt appended to the file.
	m.dropLastPrompt(mark.text)
	// A turn that triggered compaction took its summary with it: the summary
	// is stored after the prompt being cut. Ask the store directly rather than
	// through noteCompaction, so the note stays truthful even when the current
	// provider has no known window and compaction is off.
	m.compacted = m.sessions.HasCompaction(sessionApp, sessionUser, m.sessionID)

	m.input.SetValue(prompt)
	m.input.CursorEnd()
	m.history = append(m.history, line{kindSys, "↩ " + i18n.T("rolled back to the previous message")})
	m.statusText = i18n.T("the message is back in the input — edit it and send again")
	return true
}

// rewindFiles takes the last turn's changes back on disk and says what came
// back — and, just as loudly, what a shell command changed that nobody can take
// back.
//
// verbose adds the "there was nothing to undo" line, which is worth saying when
// the user asked for files only, and not worth it when a rewind also took the
// conversation back: a turn that wrote nothing is not a problem there.
func (m *uiModel) rewindFiles(verbose bool) {
	if !dmtools.HasJournal() {
		if verbose {
			m.statusText = i18n.T("no file changes were recorded for the last turn")
		}
		return
	}
	rep := dmtools.UndoTurn()
	if len(rep.Restored) > 0 {
		m.history = append(m.history, line{kindSys, "↩ " + i18n.T("files restored on disk: ") + shortList(rep.Restored, 4)})
	}
	for _, e := range rep.Errors {
		m.history = append(m.history, line{kindErr, "↩ " + i18n.T("could not restore a file: ") + e})
	}
	if len(rep.Unrestorable) > 0 {
		m.history = append(m.history, line{kindErr, i18n.T("changed by a shell command and not restored: ") + shortList(rep.Unrestorable, 4)})
	}
	// A journal that could not be written is reported here rather than at the
	// moment it failed: the turn went on, and this is the moment it matters.
	if err := dmtools.JournalProblem(); err != nil {
		m.history = append(m.history, line{kindErr, i18n.T("the file journal could not be written, so older turns may not be restorable: ") + err.Error()})
	}
}

// shortList renders a file list for a transcript line: relative to the
// workspace when the file is inside it, otherwise just the base name, capped at
// n entries with the remainder counted rather than dumped — a rewind that
// restored two hundred files must say "+196", not wrap the screen.
func shortList(paths []string, n int) string {
	short := make([]string, 0, len(paths))
	for _, p := range paths {
		short = append(short, shortPath(p))
	}
	if len(short) <= n {
		return strings.Join(short, ", ")
	}
	return strings.Join(short[:n], ", ") + fmt.Sprintf(" … +%d", len(short)-n)
}

// shortPath trims a workspace path to the form a user recognises: relative
// inside the root, base name outside it.
func shortPath(p string) string {
	if root := dmtools.Root(); root != "" {
		if rel, err := filepath.Rel(root, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel
		}
	}
	return filepath.Base(p)
}

// dropLastPrompt removes the most recent prompt from both halves of the recall
// list: the in-memory slice ↑/↓ walks, and the on-disk file the next start
// loads.
//
// The two used to disagree — the file was deliberately left alone, so a
// rewound prompt vanished for the session and came back with the next one.
// That made an undo half-permanent depending on a fact the user cannot see.
// The disk erase is guarded (see removeLastPromptHistory): a second session's
// newer entry is never eaten, and if the file cannot be rewritten, the memory
// drop still stands.
func (m *uiModel) dropLastPrompt(text string) {
	if n := len(m.promptHistory); n > 0 {
		m.promptHistory = m.promptHistory[:n-1]
	}
	if m.histPos > len(m.promptHistory) {
		m.histPos = len(m.promptHistory)
	}
	removeLastPromptHistory(text)
}

// clearScreen empties the transcript.
//
// It is one method because three things now do the same thing: /clear, the
// palette entry and ctrl+l. They used to be written out separately, and the
// palette's copy had already drifted — it forgot followVP, so clearing from
// ctrl+p left the viewport scrolled past the bottom of an empty transcript.
//
// The session is deliberately untouched. "Clear the screen" is about what is
// on it; wiping the conversation behind it is /new's job, and conflating the
// two is how a user loses a transcript they meant to keep.
func (m *uiModel) clearScreen() {
	m.history = nil
	// The expandable results were addresses in the history that has just gone.
	m.clippedResults = nil
	m.historyDirty = true
	m.followVP()
}

// newSession starts a fresh conversation and leaves the old one on disk.
//
// The previous session is not discarded: /sessions is what makes it reachable
// again, so a user who starts a new chat by accident gets it back with one
// keypress instead of having lost it.
func (m *uiModel) newSession(title string) {
	prev := m.sessionID
	m.sessionID = newSessionID()
	m.turnCount = 0
	m.toolCallCount = 0
	m.compacted = false
	m.promptMarks = nil
	// The jump key's walk is a position in this session's transcript, and a new
	// session has a different one. Carried over it would start the walk halfway
	// down a transcript it has never seen.
	m.jumpFrom = -1
	// An attachment belongs to the prompt it was going to ride with, and /new is
	// a different conversation. Carrying it over would attach the previous
	// session's screenshot to the first message of this one.
	m.pending = nil
	// The change tally belongs to the session that produced it. Carrying the
	// numbers into a fresh session would report edits the new one never made,
	// against files it has never opened.
	dmtools.ResetChanges()
	// The workspace's tabs belong to the session that opened them: a new
	// conversation starting from the previous one's open files reads as the
	// old session continuing. The change tally reset above is what makes the
	// tabs stop coming back on the next ctrl+e; this is what clears the ones
	// already open.
	if m.ed != nil {
		m.ed.CloseAllTabs()
	}
	if m.sessions != nil {
		if id, err := m.sessions.Ensure(m.ctx, sessionApp, sessionUser, m.sessionID); err == nil {
			m.sessionID = id
		} else {
			m.statusText = i18n.T("could not start a new session: ") + err.Error()
		}
		if name := strings.TrimSpace(title); name != "" {
			m.sessions.Rename(sessionApp, sessionUser, m.sessionID, name)
		}
	}
	// The new conversation gets its own checkpoints; the old ones stay on disk
	// for the old session, which /sessions can still switch back to.
	m.bindJournal()
	label := i18n.T("session reset")
	if prev != "" && prev != m.sessionID {
		label = i18n.T("new session") + " — " + prev + " " + i18n.T("is kept, see /sessions")
	}
	// A new conversation is a new transcript, and the indices the clipped
	// results were keyed by mean rows that no longer exist.
	//
	// The reading streak goes with it: those were reads of work the user has now
	// put behind them, and a note arriving on the third call of a fresh session
	// would be counting something nobody asked to count.
	if m.guard != nil {
		m.guard.Reset()
	}
	m.clippedResults = nil
	m.history = append(m.history, line{kindSys, label})
	m.historyDirty = true
	// Dropping the attachments empties the pending strip, and the rows it held go
	// back to the transcript.
	m.layout()
	m.followVP()
}

// switchSession moves the session to another conversation on disk.
//
// The runner is not rebuilt: it is handed the session id on every turn, so
// pointing m.sessionID at another id is the whole switch. What does have to be
// reset is what the UI accumulated for the old one — the marks a rewind would
// cut at, and the counters the sidebar reports.
func (m *uiModel) switchSession(id string) {
	if m.busy {
		// The same reason a mode switch is refused mid-turn: the runner is
		// mid-conversation, and moving the id under it would send the rest of
		// the turn into a different history.
		m.statusText = i18n.T("wait for the turn to finish before switching sessions")
		return
	}
	if m.sessions == nil {
		m.statusText = i18n.T("this session has no session store")
		return
	}
	id = strings.TrimSpace(id)
	if id == "" || id == m.sessionID {
		return
	}
	// Discover returns a count rather than an error, and reports what went
	// wrong through LastWriteError, so there is nothing to check here.
	m.sessions.Discover(m.ctx, sessionApp, sessionUser)

	prev := m.sessionID
	m.sessionID = id
	m.promptMarks = nil
	m.pending = nil
	m.turnCount = 0
	m.toolCallCount = 0
	m.compacted = false
	m.lastTool = ""
	// Another conversation has its own file history; a rewind here must not
	// reach into the files the previous session's turns touched.
	m.bindJournal()
	// The workspace's tabs belong to the conversation that opened them; a
	// resumed one starts from its own files, not the previous session's.
	if m.ed != nil {
		m.ed.CloseAllTabs()
	}
	// Another conversation's transcript follows this line, and an index from the
	// previous one would point into it.
	m.clippedResults = nil
	m.history = append(m.history, line{kindSys, i18n.T("switched session from ") + prev})
	m.summariseSession(id)
	m.statusText = i18n.T("session: ") + id
	m.historyDirty = true
	m.layout()
	m.followVP()
}

// summariseSession prints the tail of another conversation into the transcript.
//
// Switching without it would show an empty screen next to a model that
// remembers everything, which reads as a bug rather than as a switch. A few
// exchanges are enough to place the user; holding the whole history is the
// model's job, not the screen's to print.
func (m *uiModel) summariseSession(id string) {
	tr, err := m.sessions.TranscriptOf(sessionApp, sessionUser, id, sessionSummaryTurns)
	if err != nil {
		m.history = append(m.history, line{kindErr, i18n.T("could not read that session: ") + err.Error()})
		m.historyDirty = true
		m.followVP()
		return
	}
	m.compacted = m.sessions.HasCompaction(sessionApp, sessionUser, id)
	if tr.Title != "" {
		m.history = append(m.history, line{kindSys, "— " + tr.Title + " —"})
	}
	if tr.Truncated {
		m.history = append(m.history, line{kindSys, i18n.T("only the last events of that session were loaded")})
	}
	if len(tr.Turns) == 0 {
		m.history = append(m.history, line{kindSys, i18n.T("that session has no messages yet")})
	}
	for _, t := range tr.Turns {
		m.history = append(m.history, line{kindUser, truncate(t.User, 400)})
		if t.Broken {
			// Marked rather than omitted: a prompt with no answer is a fact
			// about the session, and printing it bare would look like a bug.
			m.history = append(m.history, line{kindSys, i18n.T("(no answer — that turn was cut short)")})
			continue
		}
		m.printTurn(t)
	}
	m.historyDirty = true
	m.followVP()
}

// noteCompaction asks the store whether this session has produced a summary.
// The summary is appended by ADK's compaction processor, not yielded through
// runner.Run, so the turn's own event stream cannot say it happened. Once the
// answer is yes it stays yes until a rewind removes the summary, so this asks
// only while it is still false.
func (m *uiModel) noteCompaction() {
	if m.compacted || m.sessions == nil {
		return
	}
	m.compacted = m.sessions.HasCompaction(sessionApp, sessionUser, m.sessionID)
}

// printTurn draws one restored turn.
//
// Every entry is drawn, and through the same functions the live turn draws them:
// a tool result carrying a diff becomes the result row *and* the change block,
// because that is what it became when it happened. The prose-only version is how
// this used to render, and it dropped the whole of a turn's working — a
// resumed session read as a conversation with none of the code in it, while the
// store had every call, result and diff all along.
func (m *uiModel) printTurn(t memsession.Turn) {
	for _, e := range t.Entries {
		switch e.Kind {
		case memsession.EntryAgent:
			m.history = append(m.history, line{kindAgent, truncate(e.Text, 800)})
		case memsession.EntryTool:
			if e.Call == nil {
				continue
			}
			m.history = append(m.history, line{kindTool, toolLine(e.Call.Name, e.Call.Args)})
		case memsession.EntryToolResult:
			if e.Result == nil {
				continue
			}
			summary, full, diff := renderToolResponseFull(e.Result)
			m.history = append(m.history, line{kindToolRes, summary})
			// A restored result is expandable for the same reason a live one is:
			// the marker it carries promises the rest, and the raw response is
			// right here — a resumed session that could not keep that promise
			// would make the feature depend on having watched the turn happen.
			m.keepClipped(len(m.history)-1, summary, full)
			if diff != "" {
				m.history = append(m.history, line{kindDiff, diff})
			}
		}
	}
}

// reportStoreProblem surfaces a failed session write once, in the transcript
// and the status line, and then forgets it — a store that cannot be written
// would otherwise repeat the same complaint on every token of every turn.
func (m *uiModel) reportStoreProblem() {
	if m.sessions == nil {
		return
	}
	err := m.sessions.LastWriteError()
	if err == nil {
		return
	}
	m.sessions.ClearWriteError()
	m.statusText = i18n.T("sessions are not being saved: ") + err.Error()
	m.history = append(m.history, line{kindErr,
		i18n.T("this session could not be written to disk: ") + err.Error()})
	m.historyDirty = true
}
