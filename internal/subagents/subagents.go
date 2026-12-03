// Package subagents reads the agent definitions a workspace keeps on disk.
//
// A definition is a Markdown file with frontmatter, in one of the layouts the
// tools people already use:
//
//	.dmcode/agents/reviewer.md
//	.opencode/agents/reviewer.md
//	.claude/agents/reviewer.md
//	~/.config/dmcode/agents/reviewer.md      (and the two others, globally)
//
//	---
//	name: Reviewer
//	description: Reads a change with a critical eye
//	tools: read_file, grep, git_diff
//	model: gpt-4o
//	mode: subagent
//	---
//	You review changes. Report only what you can point at.
//
// The id is the file name without `.md`, so `sub_agent` names it `reviewer`.
// The body is the instruction the delegated agent runs on.
//
// Two fields are the reason this exists at all. `tools` narrows what the
// delegated agent can reach — the acceptance for the whole feature is an agent
// that names two read tools and therefore cannot write. `model` picks the
// endpoint, which is also a cost lever: a cheap model for surveying, a strong
// one for review.
package subagents

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"google.golang.org/adk/v2/tool"
	"gopkg.in/yaml.v3"

	"github.com/dedomorozoff/dmcode/internal/skills"
)

// Mode says how an agent is meant to be used.
type Mode string

const (
	// ModeSubagent is an agent `sub_agent` may delegate to. It is the default:
	// a file that says nothing about mode is one written to be called.
	ModeSubagent Mode = "subagent"
	// ModePrimary is an agent meant to be the conversation itself. This version
	// reads the field and lists it, and refuses to delegate to it — see the
	// note in the README rather than a silent downgrade.
	ModePrimary Mode = "primary"
)

// Agent is one file.
type Agent struct {
	// ID is what `sub_agent` names: the file name without .md.
	ID string
	// Name is the frontmatter label, shown in /agents. It is not the id.
	Name        string
	Description string
	// Tools narrows the delegated agent's instrument set. Empty means the
	// default read-only set.
	Tools []string
	// Model is a `provider/model`, a model name, or a provider label. Empty
	// means the session's endpoint.
	Model string
	Mode  Mode
	// Body is the instruction the agent runs on.
	Body   string
	Path   string
	Source string
}

// Catalog is what a workspace offers, plus what could not be read.
type Catalog struct {
	Agents []Agent
	Notes  []string
}

// ByID finds a definition by the id a caller names.
func (c Catalog) ByID(id string) (Agent, bool) {
	for _, a := range c.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

// IDs is every id, sorted.
func (c Catalog) IDs() []string {
	out := make([]string, 0, len(c.Agents))
	for _, a := range c.Agents {
		out = append(out, a.ID)
	}
	sort.Strings(out)
	return out
}

// Delegatable is what `sub_agent` may name: everything but a primary agent.
func (c Catalog) Delegatable() []Agent {
	out := make([]Agent, 0, len(c.Agents))
	for _, a := range c.Agents {
		if a.Mode == ModePrimary {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Describe is the block the delegation tool's description carries.
//
// It exists because an agent the model cannot see is an agent it will never
// name: the description is the only place a model learns these ids exist, and a
// definition with no description would be offered as a bare name — which is
// worse than not offering it, because the model would then guess.
func (c Catalog) Describe() string {
	var lines []string
	for _, a := range c.Delegatable() {
		desc := oneLine(a.Description)
		if desc == "" {
			desc = oneLine(firstSentence(a.Body))
		}
		if desc == "" {
			continue
		}
		lines = append(lines, "  - "+a.ID+": "+desc)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\nSpecialist agents you may name in the agent argument:\n" + strings.Join(lines, "\n")
}

// Restrict is the tool set a definition allows.
//
// A named tool that the session does not have is returned in unknown rather
// than dropped in silence: the caller prints it, because an agent that believes
// it has grep and does not is an agent whose reports come back thin for a
// reason nobody can see.
//
// The delegation tool and the question tool are removed however they are named.
// Recursion turns one question into a tree of them, and a prompt from inside a
// delegation is one whose context the user cannot see.
func Restrict(set []tool.Tool, names []string) (out []tool.Tool, unknown []string) {
	want := map[string]bool{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			want[n] = true
		}
	}
	for _, t := range set {
		if want[t.Name()] {
			delete(want, t.Name())
			if reserved(t.Name()) {
				continue
			}
			out = append(out, t)
		}
	}
	for n := range want {
		unknown = append(unknown, n)
	}
	sort.Strings(unknown)
	return out, unknown
}

// reserved reports a tool a delegation may never have.
func reserved(name string) bool {
	return name == "sub_agent" || name == "ask_user"
}

// Discover reads the agent folders under root and the user's home.
func Discover(root string) Catalog {
	home, _ := os.UserHomeDir()
	configHome := ""
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		configHome = x
	} else if home != "" {
		configHome = filepath.Join(home, ".config")
	}
	return DiscoverIn(root, home, configHome)
}

// DiscoverIn is the same with the directories named, for a test.
//
// Later sources override earlier ones and the project beats the global folder —
// the layout skills and commands already use, so one rule covers all three.
func DiscoverIn(root, home, configHome string) Catalog {
	if root == "" {
		return Catalog{}
	}
	global := func(base string, parts ...string) string {
		if base == "" {
			return ""
		}
		return filepath.Join(append([]string{base}, parts...)...)
	}
	dirs := []string{
		global(home, ".claude", "agents"),
		global(configHome, "opencode", "agents"),
		global(configHome, "dmcode", "agents"),
		filepath.Join(root, ".claude", "agents"),
		filepath.Join(root, ".opencode", "agents"),
		filepath.Join(root, ".dmcode", "agents"),
	}

	var out Catalog
	seen := map[string]int{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			a, err := parse(path, strings.TrimSuffix(e.Name(), ".md"))
			if err != nil {
				out.Notes = append(out.Notes, fmt.Sprintf("agents: %s: %v", path, err))
				continue
			}
			a.Source = dir
			if i, ok := seen[a.ID]; ok {
				out.Agents[i] = a
				continue
			}
			seen[a.ID] = len(out.Agents)
			out.Agents = append(out.Agents, a)
		}
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].ID < out.Agents[j].ID })
	return out
}

func parse(path, id string) (Agent, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Agent{}, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	fm, body := skills.SplitFrontmatter(text)
	var meta frontmatter
	if strings.TrimSpace(fm) != "" {
		if err := yaml.Unmarshal([]byte(fm), &meta); err != nil {
			return Agent{}, fmt.Errorf("frontmatter: %w", err)
		}
	}
	if strings.TrimSpace(body) == "" {
		return Agent{}, fmt.Errorf("the file has no instruction after its frontmatter")
	}
	mode, err := parseMode(strings.TrimSpace(meta.Mode))
	if err != nil {
		return Agent{}, err
	}
	return Agent{
		ID:          id,
		Name:        strings.TrimSpace(meta.Name),
		Description: strings.Join(strings.Fields(meta.Description), " "),
		Tools:       meta.Tools.list(),
		Model:       strings.TrimSpace(meta.Model),
		Mode:        mode,
		Body:        strings.TrimSpace(body),
		Path:        path,
	}, nil
}

func parseMode(s string) (Mode, error) {
	switch strings.ToLower(s) {
	case "", "subagent", "sub":
		return ModeSubagent, nil
	case "primary", "main":
		return ModePrimary, nil
	}
	// Not a note: a mode the file's author wrote and this version does not know
	// would otherwise become the default in silence, and the default is what
	// makes the agent callable.
	return "", fmt.Errorf("mode %q is not one of primary, subagent", s)
}

type frontmatter struct {
	Name        string     `yaml:"name"`
	Description string     `yaml:"description"`
	Tools       stringList `yaml:"tools"`
	Model       string     `yaml:"model"`
	Mode        string     `yaml:"mode"`
}

// stringList accepts both shapes these files are written in: a
// comma-separated string and a YAML list.
//
// commands.allowedTools is the same decoder for its own list, and the two are
// deliberately not shared: they decode two fields that mean different things
// (which tools a command may *execute* through, and which tools a delegated
// agent may *reach*), and a shared type across two leaf packages would be a
// third package to keep in step for twelve lines of yaml.v3 plumbing.
type stringList []string

func (s *stringList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		for _, part := range strings.Split(node.Value, ",") {
			if p := strings.TrimSpace(part); p != "" {
				*s = append(*s, p)
			}
		}
		return nil
	}
	var list []string
	if err := node.Decode(&list); err != nil {
		return err
	}
	for _, v := range list {
		if v = strings.TrimSpace(v); v != "" {
			*s = append(*s, v)
		}
	}
	return nil
}

func (s stringList) list() []string { return []string(s) }

// oneLine collapses whitespace so a definition's prose fits one row.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return s
}

// firstSentence is the fallback description for a file that has none.
//
// A leading Markdown heading is a title, not a description — "Explore" says
// less than the sentence under it — so it is held back as a last resort.
func firstSentence(body string) string {
	heading := ""
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if heading == "" {
				heading = strings.TrimSpace(strings.TrimLeft(line, "#"))
			}
			continue
		}
		if i := strings.IndexAny(line, ".!"); i > 0 && i < len(line)-1 {
			return line[:i+1]
		}
		return line
	}
	return heading
}
