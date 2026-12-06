package ui

import (
	"strings"
	"testing"
)

// The `@` list is the workspace's files, offered under a title that says so:
// the same picker draws the commands, and a row that names a file must not be
// taken for a command.
func TestATypedMentionOpensTheFileList(t *testing.T) {
	m := modeModel(t)
	m.atFiles = []string{
		"internal/ui/render.go",
		"internal/ui/theme.go",
		"internal/tools/files.go",
		"README.md",
	}

	setupKeys{m: m}.type_("look at @rend")

	if len(m.suggest) == 0 {
		t.Fatal("typing @rend offered nothing")
	}
	if !m.suggestFiles {
		t.Error("the list does not know it is holding files")
	}
	if got := m.suggest[0].text; got != "@internal/ui/render.go" {
		t.Errorf("first row is %q, want the file whose name matches", got)
	}
	if title := m.suggestBox(); !strings.Contains(title, "files") {
		t.Errorf("the list is titled %q, not as a file list", title)
	}
}

// Enter on a file row writes the path into the mention. It does not replace the
// line — the sentence around the mention is the user's — and it does not send
// the prompt, because the path is one word of it.
func TestChoosingAMentionCompletesTheWord(t *testing.T) {
	m := modeModel(t)
	m.atFiles = []string{"internal/ui/render.go", "internal/ui/theme.go"}

	before := len(m.history)
	keys := setupKeys{m: m}.type_("look at @rend")
	keys = keys.enter()

	if got := m.input.Value(); got != "look at @internal/ui/render.go " {
		t.Fatalf("the input holds %q", got)
	}
	if got := len(m.history); got != before {
		t.Fatalf("Enter sent the prompt: %d new transcript rows", got-before)
	}
	if len(m.suggest) != 0 {
		t.Error("the list stayed up after the mention was completed")
	}
}

// A mention is completed where the cursor is, which is the end of the text. A
// `@` behind the cursor is part of a sentence someone is still typing, and
// rewriting that word would replace text the user is not looking at.
func TestAMentionInTheMiddleOfALineIsNotCompleted(t *testing.T) {
	m := modeModel(t)
	m.atFiles = []string{"internal/ui/render.go"}

	setupKeys{m: m}.type_("look at @rend and fix it")

	if len(m.suggest) != 0 {
		t.Errorf("a mention followed by text offered %d rows", len(m.suggest))
	}
	if frag, _, ok := atToken("look at @rend and fix it"); ok {
		t.Errorf("atToken accepted %q as a mention to complete", frag)
	}
}

// An address is not a file. The `@` has to start the word for the list to have
// anything to do with it.
func TestAnAddressIsNotAMention(t *testing.T) {
	if _, _, ok := atToken("mail dedomorozoff@gmail.com"); ok {
		t.Error("an email address opened the file list")
	}
	if _, _, ok := atToken("C:\\Users\\a\\b@c"); ok {
		t.Error("a path containing @ opened the file list")
	}
	if _, start, ok := atToken("see @"); !ok || start != 4 {
		t.Errorf("a bare @ at the end of a line did not open the list: ok=%v start=%d", ok, start)
	}
}

// The list belongs to the folder it was walked in. /cd drops it, and a walk that
// lands after the change is dropped too — a path from the previous tree is one
// the boundary refuses.
func TestTheFileListFollowsTheFolder(t *testing.T) {
	m := modeModel(t)
	m.workDir = "old"
	m.handleAtFiles(atFilesMsg{root: "old", files: []string{"a.go"}})
	if len(m.atFiles) != 1 {
		t.Fatal("the walk was not taken")
	}

	// A walk for a folder the session has left is not the answer to anything.
	m.handleAtFiles(atFilesMsg{root: "elsewhere", files: []string{"b.go"}})
	if len(m.atFiles) != 1 || m.atFiles[0] != "a.go" {
		t.Errorf("a stale walk replaced the list: %v", m.atFiles)
	}

	m.forgetAtFiles()
	if m.atFiles != nil || m.atAsked {
		t.Error("/cd left the previous folder's file list in place")
	}
}

// The commands and the files share one picker, so the flag that says which is
// up has to be cleared when the input stops being a mention — otherwise a `/`
// list is titled as files and Enter on its first row completes a mention.
func TestThePickerKnowsACommandFromAFile(t *testing.T) {
	m := modeModel(t)
	m.atFiles = []string{"internal/ui/render.go"}

	setupKeys{m: m}.type_("@rend")
	if !m.suggestFiles {
		t.Fatal("the mention did not switch the picker to files")
	}
	// A command list is the whole input being a command, so the line is
	// replaced rather than appended to: "/he" after a mention is not a command.
	m.input.SetValue("/he")
	m.updateSuggest()
	if m.suggestFiles {
		t.Error("the picker still calls itself a file list after a command was typed")
	}
	if len(m.suggest) == 0 || m.suggest[0].text[0] != '/' {
		t.Errorf("the command list holds %v", m.suggest)
	}
}
