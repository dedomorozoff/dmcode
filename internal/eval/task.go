// Package eval runs the workspace's evaluation tasks against dmcode's headless
// interface and grades the result.
//
// A task is a small fixture repository, a prompt, a budget and one or more
// verification checks. The harness copies the fixture to a temporary directory,
// runs one headless turn there with the built binary, diffs the workspace,
// runs the checks and records the outcome. It never lets an agent see another
// task's workspace, the user's session store or the repository's real files.
package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Check is one command that grades a finished task run.
type Check struct {
	Name           string `json:"name,omitempty"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// Budget bounds one task run. The harness enforces both: it passes MaxTurns to
// the headless turn and cancels the turn at TimeoutSeconds.
type Budget struct {
	MaxTurns       int `json:"max_turns"`
	TimeoutSeconds int `json:"timeout_seconds"`
}

// Task is one eval case, loaded from <suite>/tasks/<dir>/task.json.
type Task struct {
	ID      string  `json:"id,omitempty"`
	Title   string  `json:"title,omitempty"`
	Prompt  string  `json:"prompt"`
	Fixture string  `json:"fixture,omitempty"`
	Budget  Budget  `json:"budget"`
	Checks  []Check `json:"checks"`
	// Dir is the directory task.json was loaded from. It is filled by the
	// loader, not read from the file.
	Dir string `json:"-"`
}

// FixtureDir is the absolute path to the task's fixture repository.
func (t Task) FixtureDir() string {
	name := t.Fixture
	if name == "" {
		name = "fixture"
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(t.Dir, filepath.FromSlash(name))
}

// LoadTask reads and validates one task.json file.
func LoadTask(taskFile string) (Task, error) {
	dir := filepath.Dir(taskFile)
	data, err := os.ReadFile(taskFile)
	if err != nil {
		return Task{}, err
	}
	var t Task
	if err := json.Unmarshal(data, &t); err != nil {
		return Task{}, fmt.Errorf("%s: %w", taskFile, err)
	}
	t.Dir = dir
	if strings.TrimSpace(t.ID) == "" {
		t.ID = filepath.Base(dir)
	}
	t.Title = strings.TrimSpace(t.Title)
	t.Prompt = strings.TrimSpace(t.Prompt)
	if t.Prompt == "" {
		return Task{}, fmt.Errorf("%s: prompt is required", taskFile)
	}
	if t.Budget.MaxTurns <= 0 {
		return Task{}, fmt.Errorf("%s: budget.max_turns must be greater than zero", taskFile)
	}
	if t.Budget.TimeoutSeconds <= 0 {
		return Task{}, fmt.Errorf("%s: budget.timeout_seconds must be greater than zero", taskFile)
	}
	if len(t.Checks) == 0 {
		return Task{}, fmt.Errorf("%s: at least one check is required", taskFile)
	}
	for i := range t.Checks {
		c := &t.Checks[i]
		c.Command = strings.TrimSpace(c.Command)
		if c.Command == "" {
			return Task{}, fmt.Errorf("%s: checks[%d].command is required", taskFile, i)
		}
		if strings.TrimSpace(c.Name) == "" {
			c.Name = c.Command
		}
		if c.TimeoutSeconds <= 0 {
			c.TimeoutSeconds = 120
		}
	}
	fixture := t.FixtureDir()
	info, err := os.Stat(fixture)
	if err != nil {
		return Task{}, fmt.Errorf("%s: fixture: %w", taskFile, err)
	}
	if !info.IsDir() {
		return Task{}, fmt.Errorf("%s: fixture %s is not a directory", taskFile, fixture)
	}
	return t, nil
}

// Discover returns the suite's tasks in id order.
func Discover(suiteDir string) ([]Task, error) {
	tasksDir := filepath.Join(suiteDir, "tasks")
	entries, err := os.ReadDir(tasksDir)
	if err != nil {
		return nil, fmt.Errorf("read suite %s: %w", suiteDir, err)
	}
	var tasks []Task
	seen := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		taskFile := filepath.Join(tasksDir, entry.Name(), "task.json")
		if _, err := os.Stat(taskFile); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		t, err := LoadTask(taskFile)
		if err != nil {
			return nil, err
		}
		if prev, dup := seen[t.ID]; dup {
			return nil, fmt.Errorf("duplicate task id %q in %s and %s", t.ID, prev, taskFile)
		}
		seen[t.ID] = taskFile
		tasks = append(tasks, t)
	}
	if len(tasks) == 0 {
		return nil, fmt.Errorf("suite %s has no tasks under %s", suiteDir, tasksDir)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks, nil
}
