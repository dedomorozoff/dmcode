package agent

import (
	"strings"
	"testing"

	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/subagents"
)

// defs is a catalog with one definition, for the prepare tests.
func defs(a subagents.Agent) subagents.Catalog {
	if a.Mode == "" {
		a.Mode = subagents.ModeSubagent
	}
	return subagents.Catalog{Agents: []subagents.Agent{a}}
}

// TestADefinitionNarrowsTheToolSet is the acceptance from the plan: an agent
// that names two read tools reaches those two and nothing else. `write_file` is
// in the set it is drawn from, so a restriction that did nothing would show.
func TestADefinitionNarrowsTheToolSet(t *testing.T) {
	h := &subRunner{
		readOnly: []tool.Tool{
			named(t, "read_file"), named(t, "grep"), named(t, "list_dir"), named(t, "write_file"),
		},
		agents: defs(subagents.Agent{ID: "look", Tools: []string{"read_file", "grep"}}),
	}
	d, err := h.prepare(subArgs{Agent: "look"})
	if err != nil {
		t.Fatal(err)
	}
	got := names(d.tools)
	if len(got) != 2 || !got["read_file"] || !got["grep"] {
		t.Fatalf("tools = %v, want read_file and grep only", got)
	}
	if got["write_file"] {
		t.Error("a narrowed agent could write")
	}
}

// TestADefinitionBringsItsOwnInstruction: the body is what the agent is, and
// the house rules about reporting stay after it whatever it specialises in.
func TestADefinitionBringsItsOwnInstruction(t *testing.T) {
	h := &subRunner{
		readOnly: []tool.Tool{named(t, "read_file")},
		agents:   defs(subagents.Agent{ID: "look", Body: "You look at things and say what you saw."}),
	}
	d, err := h.prepare(subArgs{Agent: "look"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.instruction, "You look at things") {
		t.Errorf("instruction does not start with the agent's body: %q", d.instruction)
	}
	for _, want := range []string{"path:line", "projectBriefing"} {
		if want == "projectBriefing" {
			continue
		}
		if !strings.Contains(d.instruction, want) {
			t.Errorf("instruction lost the house rules: %q", d.instruction)
		}
	}
	if !strings.HasSuffix(d.instruction, projectBriefing) {
		t.Error("instruction does not end with the project briefing")
	}
}

// TestNoAgentIsTheToolAsItWas: a caller that knows nothing about definitions
// keeps exactly the behaviour the tool had before they existed.
func TestNoAgentIsTheToolAsItWas(t *testing.T) {
	readOnly := []tool.Tool{named(t, "read_file")}
	h := &subRunner{readOnly: readOnly, agents: defs(subagents.Agent{ID: "look"})}
	d, err := h.prepare(subArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if d.instruction != subInstruction {
		t.Error("the default delegation was given a different instruction")
	}
	if len(d.tools) != len(readOnly) {
		t.Errorf("the default delegation was given %d tools, want %d", len(d.tools), len(readOnly))
	}
	if d.note != "" {
		t.Errorf("note = %q, want none", d.note)
	}
}

// TestAnUnknownAgentListsTheIDs: the parent has to be able to retry with a name
// that exists, and the ids are the only thing that makes that possible.
func TestAnUnknownAgentListsTheIDs(t *testing.T) {
	h := &subRunner{agents: subagents.Catalog{Agents: []subagents.Agent{
		{ID: "audit"}, {ID: "look"},
	}}}
	_, err := h.prepare(subArgs{Agent: "review"})
	if err == nil {
		t.Fatal("an unknown agent id was accepted")
	}
	if !strings.Contains(err.Error(), "audit") || !strings.Contains(err.Error(), "look") {
		t.Errorf("err = %v, want the available ids", err)
	}
}

// TestAPrimaryAgentIsRefusedNotDowngraded: a primary agent is written to be the
// conversation, with a write reach this tool cannot give it. Running it
// read-only would answer in a voice that assumes powers it does not have.
func TestAPrimaryAgentIsRefusedNotDowngraded(t *testing.T) {
	h := &subRunner{agents: subagents.Catalog{Agents: []subagents.Agent{
		{ID: "main", Mode: subagents.ModePrimary, Body: "you are the conversation"},
	}}}
	_, err := h.prepare(subArgs{Agent: "main"})
	if err == nil {
		t.Fatal("a primary agent was delegated to")
	}
	if !strings.Contains(err.Error(), "primary") {
		t.Errorf("err = %v, want it to say the agent is a primary one", err)
	}
}

// TestAModelThePoolLacksIsReported: a typo in `model:` must not quietly become
// the session endpoint with nobody told, because the whole reason the field
// exists is cost.
func TestAModelThePoolLacksIsReported(t *testing.T) {
	pool := []config.Provider{{Model: "main-model"}}
	h := &subRunner{pool: pool, agents: defs(subagents.Agent{ID: "look", Model: "cheap-model"})}
	d, err := h.prepare(subArgs{Agent: "look"})
	if err != nil {
		t.Fatal(err)
	}
	if d.provider.Model != "main-model" {
		t.Errorf("provider = %q, want the session's", d.provider.Model)
	}
	if !strings.Contains(d.note, "cheap-model") {
		t.Errorf("note = %q, want it to name the model that was missing", d.note)
	}
}

// TestAModelInThePoolIsChosen: three spellings, all natural in a file.
func TestAModelInThePoolIsChosen(t *testing.T) {
	pool := []config.Provider{
		{Label: "Groq", Model: "llama-3"},
		{Label: "OpenRouter", Model: "gpt-4o"},
	}
	for _, want := range []string{"OpenRouter/gpt-4o", "gpt-4o", "OpenRouter"} {
		if p, ok := matchProvider(pool, want); !ok || p.Model != "gpt-4o" {
			t.Errorf("matchProvider(%q) = %q, %v; want gpt-4o", want, p.Model, ok)
		}
	}
	if _, ok := matchProvider(pool, "nothing"); ok {
		t.Error("matchProvider found a provider that does not exist")
	}
}

// TestTheToolDescriptionAdvertisesTheAgents: the description is the only place
// a model learns the ids exist on the wire. A definition the model cannot see
// is one it will never name.
func TestTheToolDescriptionAdvertisesTheAgents(t *testing.T) {
	c := subagents.Catalog{Agents: []subagents.Agent{
		{ID: "reviewer", Mode: subagents.ModeSubagent, Description: "Reads a change critically", Body: "body"},
	}}
	tl, err := SubAgentTool(nil, []tool.Tool{named(t, "read_file")}, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	decl, ok := any(tl).(interface {
		Declaration() *genai.FunctionDeclaration
	})
	if !ok {
		t.Fatal("the delegation tool has no declaration")
	}
	desc := decl.Declaration().Description
	if !strings.Contains(desc, "reviewer: Reads a change critically") {
		t.Errorf("description does not advert the agent: %q", desc)
	}
}
