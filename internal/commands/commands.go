// Package commands is a workspace's own slash commands.
//
// A command is a Markdown file with frontmatter, in one of the layouts the
// tools people already use:
//
//	.dmcode/commands/review.md
//	.opencode/commands/review.md
//	.claude/commands/review.md
//	~/.config/dmcode/commands/review.md      (and the two others, globally)
//
// The id is the file name without `.md`, so `/review` is `review.md`. A file is
// not a program: it is a prompt with holes in it, and running `/review
// src/auth.ts` sends the expanded body to the model as if the user had typed it.
//
//	---
//	description: Review a file
//	argument-hint: <path>
//	allowed-tools: read_file, grep
//	---
//	Review @$1 and report only what you can point at.
//
// Three substitutions, and each has a reason to be narrow:
//
//   - `$ARGUMENTS` is everything after the command name; `$1`…`$9` are the
//     words in it. Anything that looks like a variable but is not one of these
//     is left alone, because a prompt is prose and `$HOME` in prose is a word.
//   - `@path` inlines a file, bounded, and only through the caller's reader —
//     which is the workspace boundary the tools already use. A command is not a
//     way around it.
//   - !`cmd` runs a command, and only when the frontmatter lists `run_command`
//     in `allowed-tools`. A shared repository's command file runs on the
//     reader's machine, so a substitution that executes is something the author
//     had to ask for by name.
package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/dedomorozoff/dmcode/internal/skills"
)

// Command is one file.
type Command struct {
	// ID is what the user types after the slash: the file name without .md.
	ID string
	// Description is what the `/` list shows.
	Description string
	// ArgumentHint is shown beside a command that takes arguments, so that
	// `/review` says `<path>` before the user has to guess.
	ArgumentHint string
	// Agent and Model are frontmatter fields this version reads and does not
	// act on. They are parsed rather than ignored because a field that silently
	// does nothing is the thing this repository keeps writing tests about; the
	// note in Catalog.Notes says so at load time.
	Agent        string
	Model        string
	AllowedTools []string
	Body         string
	Path         string
	Source       string
	// Project reports whether the file came from the workspace rather than the
	// user's global configuration, so a trust gate can skip project commands
	// without dropping the user's own.
	Project bool
}

// Catalog is what a workspace offers, plus what could not be read.
type Catalog struct {
	Commands []Command
	Notes    []string
}

// ByID finds a command by the name a user typed.
func (c Catalog) ByID(id string) (Command, bool) {
	for _, cmd := range c.Commands {
		if cmd.ID == id {
			return cmd, true
		}
	}
	return Command{}, false
}

// IDs is the list of names, sorted, for a report.
func (c Catalog) IDs() []string {
	out := make([]string, 0, len(c.Commands))
	for _, cmd := range c.Commands {
		out = append(out, cmd.ID)
	}
	sort.Strings(out)
	return out
}

// Discover reads the command folders under root and the user's home.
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

// DiscoverProject reads only the command folders inside root, for a caller
// gating project-supplied configuration on workspace trust.
func DiscoverProject(root string) Catalog {
	if root == "" {
		return Catalog{}
	}
	return discoverSources(0, []string{
		filepath.Join(root, ".claude", "commands"),
		filepath.Join(root, ".opencode", "commands"),
		filepath.Join(root, ".dmcode", "commands"),
	})
}

// DiscoverIn is the same with the directories named, for a test.
//
// Later sources override earlier ones and the project beats the global folder —
// the same precedence skills use, for the same reason: a repository that ships
// `/review` means it.
func DiscoverIn(root, home, configHome string) Catalog {
	var sources []string
	global := func(base, name string) string {
		if base == "" {
			return ""
		}
		return filepath.Join(base, name)
	}
	sources = append(sources,
		global(home, filepath.Join(".claude", "commands")),
		global(configHome, filepath.Join("opencode", "commands")),
		global(configHome, filepath.Join("dmcode", "commands")))
	projectFrom := len(sources)
	if root != "" {
		sources = append(sources,
			filepath.Join(root, ".claude", "commands"),
			filepath.Join(root, ".opencode", "commands"),
			filepath.Join(root, ".dmcode", "commands"))
	}
	return discoverSources(projectFrom, sources)
}

// discoverSources reads the directories in precedence order. Sources from
// projectFrom on are the workspace's own, and are marked Project so a trust
// gate can leave the user's global commands alone.
func discoverSources(projectFrom int, sources []string) Catalog {
	var out Catalog
	seen := map[string]int{}
	for i, dir := range sources {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			cmd, err := parse(path, strings.TrimSuffix(e.Name(), ".md"))
			if err != nil {
				out.Notes = append(out.Notes, fmt.Sprintf("commands: %s: %v", path, err))
				continue
			}
			cmd.Source = dir
			cmd.Project = i >= projectFrom
			if i, ok := seen[cmd.ID]; ok {
				out.Commands[i] = cmd
				continue
			}
			seen[cmd.ID] = len(out.Commands)
			out.Commands = append(out.Commands, cmd)
		}
	}
	sort.Slice(out.Commands, func(i, j int) bool { return out.Commands[i].ID < out.Commands[j].ID })
	return out
}

func parse(path, id string) (Command, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Command{}, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	fm, body := skills.SplitFrontmatter(text)
	var meta frontmatter
	if strings.TrimSpace(fm) != "" {
		if err := yaml.Unmarshal([]byte(fm), &meta); err != nil {
			return Command{}, fmt.Errorf("frontmatter: %w", err)
		}
	}
	if strings.TrimSpace(body) == "" {
		return Command{}, fmt.Errorf("the file has no prompt after its frontmatter")
	}
	return Command{
		ID:           id,
		Description:  strings.TrimSpace(meta.Description),
		ArgumentHint: strings.TrimSpace(meta.ArgumentHint),
		Agent:        strings.TrimSpace(meta.Agent),
		Model:        strings.TrimSpace(meta.Model),
		AllowedTools: meta.AllowedTools.list(),
		Body:         strings.TrimSpace(body),
		Path:         path,
	}, nil
}

type frontmatter struct {
	Description  string       `yaml:"description"`
	ArgumentHint string       `yaml:"argument-hint"`
	Agent        string       `yaml:"agent"`
	Model        string       `yaml:"model"`
	AllowedTools allowedTools `yaml:"allowed-tools"`
}

// allowedTools accepts both shapes the two tools' files use: a comma-separated
// string and a YAML list.
type allowedTools []string

func (a *allowedTools) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		for _, part := range strings.Split(node.Value, ",") {
			if p := strings.TrimSpace(part); p != "" {
				*a = append(*a, p)
			}
		}
		return nil
	}
	var list []string
	if err := node.Decode(&list); err != nil {
		return err
	}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			*a = append(*a, s)
		}
	}
	return nil
}

func (a allowedTools) list() []string { return []string(a) }

// Allows reports whether the frontmatter named a tool.
func (c Command) Allows(name string) bool {
	for _, t := range c.AllowedTools {
		if strings.EqualFold(strings.TrimSpace(t), name) {
			return true
		}
	}
	return false
}

// Executable reports whether a command file can run a shell command, either by
// asking for run_command in its frontmatter or by containing a !`…` expansion.
// Workspace trust gates these commands and leaves plain prompt commands alone.
func (c Command) Executable() bool {
	return c.Allows("run_command") || strings.Contains(c.Body, "!`")
}
