package subagents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/dedomorozoff/dmcode/internal/subagents"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func named(t *testing.T, name string) tool.Tool {
	t.Helper()
	tl, err := functiontool.New(functiontool.Config{Name: name}, func(agent.Context, struct{}) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func TestTheIDIsTheFileName(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "agents", "reviewer.md"),
		"---\nname: Reviewer\ndescription: Reads a change with a critical eye\n---\nYou review.\n")
	c := subagents.DiscoverIn(root, t.TempDir(), t.TempDir())
	if len(c.Agents) != 1 {
		t.Fatalf("agents = %v, want one", c.IDs())
	}
	a := c.Agents[0]
	if a.ID != "reviewer" || a.Name != "Reviewer" || a.Description != "Reads a change with a critical eye" {
		t.Errorf("agent = %+v", a)
	}
	if a.Mode != subagents.ModeSubagent {
		t.Errorf("mode = %q, want the default subagent", a.Mode)
	}
}

func TestTheProjectOverridesTheGlobalFolder(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, ".claude", "agents", "reviewer.md"), "Global one.\n")
	write(t, filepath.Join(root, ".dmcode", "agents", "reviewer.md"), "Project one.\n")
	c := subagents.DiscoverIn(root, home, t.TempDir())
	if len(c.Agents) != 1 {
		t.Fatalf("agents = %v, want one", c.IDs())
	}
	if !strings.Contains(c.Agents[0].Body, "Project") {
		t.Errorf("body = %q, want the project's", c.Agents[0].Body)
	}
}

func TestTheOtherLayoutsAreRead(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".opencode", "agents", "explore.md"), "Explore.\n")
	write(t, filepath.Join(root, ".claude", "agents", "audit.md"), "Audit.\n")
	c := subagents.DiscoverIn(root, t.TempDir(), t.TempDir())
	if got := strings.Join(c.IDs(), ","); got != "audit,explore" {
		t.Errorf("ids = %s, want audit,explore", got)
	}
}

func TestAFileWithNoInstructionIsReported(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "agents", "empty.md"), "---\ndescription: nothing\n---\n")
	c := subagents.DiscoverIn(root, t.TempDir(), t.TempDir())
	if len(c.Agents) != 0 {
		t.Errorf("an agent with no instruction loaded: %v", c.IDs())
	}
	if len(c.Notes) != 1 || !strings.Contains(c.Notes[0], "empty.md") {
		t.Errorf("notes = %v, want one naming the file", c.Notes)
	}
}

func TestAModeNobodyKnowsIsReported(t *testing.T) {
	// A typo in mode is not a detail: the default is what makes the agent
	// callable, so a silent fall back would run a file its author meant
	// differently.
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "agents", "a.md"), "---\nmode: primry\n---\nbody\n")
	c := subagents.DiscoverIn(root, t.TempDir(), t.TempDir())
	if len(c.Agents) != 0 || len(c.Notes) != 1 {
		t.Fatalf("agents = %v, notes = %v; want a note and no agent", c.IDs(), c.Notes)
	}
	if !strings.Contains(c.Notes[0], "primry") {
		t.Errorf("note = %q, want it to name the wrong mode", c.Notes[0])
	}
}

func TestPrimaryAgentsAreListedButNotDelegatedTo(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".dmcode", "agents", "main.md"), "---\nmode: primary\ndescription: the conversation\n---\nbody\n")
	write(t, filepath.Join(root, ".dmcode", "agents", "look.md"), "---\ndescription: looks\n---\nbody\n")
	c := subagents.DiscoverIn(root, t.TempDir(), t.TempDir())
	if got := strings.Join(c.IDs(), ","); got != "look,main" {
		t.Errorf("ids = %s, want both listed", got)
	}
	if got := c.Delegatable(); len(got) != 1 || got[0].ID != "look" {
		t.Errorf("delegatable = %+v, want only look", got)
	}
	if desc := c.Describe(); strings.Contains(desc, "main:") || !strings.Contains(desc, "look:") {
		t.Errorf("describe = %q, want look and not main", desc)
	}
}

func TestDescribeNamesWhatCanBeNamed(t *testing.T) {
	// The tool description is the only place a model learns the ids exist, so
	// a definition without a description still has to be named.
	c := subagents.Catalog{Agents: []subagents.Agent{
		{ID: "reviewer", Description: "Reads a change with a critical eye"},
		{ID: "explore", Body: "# Explore\nLooks around the tree.\nSecond line."},
	}}
	got := c.Describe()
	for _, want := range []string{"reviewer: Reads a change", "explore: Looks around the tree."} {
		if !strings.Contains(got, want) {
			t.Errorf("describe = %q, want %q", got, want)
		}
	}
	if empty := (subagents.Catalog{}).Describe(); empty != "" {
		t.Errorf("an empty catalog described itself as %q", empty)
	}
}

func TestRestrictNarrowsAndReports(t *testing.T) {
	set := []tool.Tool{named(t, "read_file"), named(t, "grep"), named(t, "write_file")}
	got, unknown := subagents.Restrict(set, []string{"read_file", "grep"})
	if len(got) != 2 {
		t.Fatalf("set = %v, want two", got)
	}
	for _, tl := range got {
		if tl.Name() == "write_file" {
			t.Error("a restriction let write_file through")
		}
	}
	if len(unknown) != 0 {
		t.Errorf("unknown = %v, want none", unknown)
	}

	_, unknown = subagents.Restrict(set, []string{"read_file", "rg"})
	if len(unknown) != 1 || unknown[0] != "rg" {
		t.Errorf("unknown = %v, want [rg]", unknown)
	}
}

func TestRestrictNeverHandsOutTheReservedTools(t *testing.T) {
	set := []tool.Tool{named(t, "read_file"), named(t, "sub_agent"), named(t, "ask_user")}
	got, unknown := subagents.Restrict(set, []string{"read_file", "sub_agent", "ask_user"})
	if len(got) != 1 || got[0].Name() != "read_file" {
		t.Errorf("set = %v, want read_file only", got)
	}
	if len(unknown) != 0 {
		t.Errorf("unknown = %v; the reserved names are known, just refused", unknown)
	}
}
