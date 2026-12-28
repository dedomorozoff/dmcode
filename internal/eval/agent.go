package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// headlessJSON is the contract `dmcode -p --output-format json` writes: one
// object on stdout with the answer, usage and any turn error.
type headlessJSON struct {
	Result string `json:"result"`
	Model  string `json:"model"`
	Calls  int    `json:"calls"`
	Usage  struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error string `json:"error"`
}

// BinaryRunner runs each task through a real dmcode binary in headless mode.
// The binary gets its own isolated state directory, while provider settings
// are read from the user's settings file so an already configured endpoint
// works without copying secrets.
func BinaryRunner(binary string, baseEnv []string) RunnerFunc {
	return func(ctx context.Context, in AgentInput) AgentOutcome {
		if binary == "" {
			exe, err := os.Executable()
			if err != nil {
				return AgentOutcome{Err: fmt.Errorf("locate dmcode binary: %w", err)}
			}
			binary = exe
		}
		if abs, err := filepath.Abs(binary); err == nil {
			binary = abs
		}
		stateDir := in.StateDir
		if stateDir == "" {
			dir, err := os.MkdirTemp("", "dmcode-eval-state-*")
			if err != nil {
				return AgentOutcome{Err: err}
			}
			defer os.RemoveAll(dir)
			stateDir = dir
		}
		args := []string{
			"-C", in.WorkDir,
			"-p", in.Task.Prompt,
			"--output-format", "json",
			"--mode", "act",
			"--no-project-config",
		}
		if in.Budget.MaxTurns > 0 {
			args = append(args, "--max-turns", strconv.Itoa(in.Budget.MaxTurns))
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = in.WorkDir
		env := baseEnv
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = isolatedEnv(env, stateDir)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()

		payload, parseErr := parseHeadlessJSON(stdout.Bytes())
		if parseErr != nil {
			msg := fmt.Sprintf("headless output is not the expected JSON: %v", parseErr)
			if runErr != nil {
				msg += "; " + runErr.Error()
			}
			if out := strings.TrimSpace(stdout.String()); out != "" {
				msg += "; stdout: " + truncateText(out, 800)
			}
			if errOut := strings.TrimSpace(stderr.String()); errOut != "" {
				msg += "; stderr: " + truncateText(errOut, 800)
			}
			return AgentOutcome{Err: errors.New(msg)}
		}
		out := AgentOutcome{
			Model:            payload.Model,
			Calls:            payload.Calls,
			PromptTokens:     payload.Usage.PromptTokens,
			CompletionTokens: payload.Usage.CompletionTokens,
			Answer:           payload.Result,
		}
		switch {
		case strings.TrimSpace(payload.Error) != "":
			out.Err = errors.New(strings.TrimSpace(payload.Error))
		case runErr != nil:
			out.Err = fmt.Errorf("headless turn exited with error: %w", runErr)
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				out.Err = fmt.Errorf("%w: %s", out.Err, truncateText(msg, 800))
			}
		case ctx.Err() != nil:
			out.Err = ctx.Err()
		}
		return out
	}
}

func parseHeadlessJSON(raw []byte) (headlessJSON, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return headlessJSON{}, errors.New("empty output")
	}
	var payload headlessJSON
	if err := json.Unmarshal(trimmed, &payload); err == nil {
		return payload, nil
	}
	// Some startup warning could land on stdout before the object; the result
	// is the last line that parses as an object.
	lines := bytes.Split(trimmed, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		if err := json.Unmarshal(line, &payload); err == nil {
			return payload, nil
		}
	}
	return headlessJSON{}, fmt.Errorf("no JSON object in %q", truncateText(string(trimmed), 200))
}

// isolatedEnv gives the agent a throwaway dmcode state directory: sessions,
// checkpoints, RAG, audit and trust never touch the user's ~/.dmcode. The
// user's global hooks, permissions, MCP servers and skills are isolated too by
// moving HOME, while DMCODE_SETTINGS_PATH keeps pointing at the user's
// settings file so provider configuration still works.
func isolatedEnv(base []string, stateDir string) []string {
	lookup := func(name string) string {
		for _, kv := range base {
			k, v, ok := strings.Cut(kv, "=")
			if ok && strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
	overrides := map[string]string{
		"DMCODE_SESSIONS_DIR":    filepath.Join(stateDir, "sessions"),
		"DMCODE_CHECKPOINTS_DIR": filepath.Join(stateDir, "checkpoints"),
		"DMCODE_RAG_DIR":         filepath.Join(stateDir, "rag"),
		"DMCODE_AUDIT_DIR":       filepath.Join(stateDir, "audit"),
		"DMCODE_TRUST_FILE":      filepath.Join(stateDir, "trust.json"),
		"HOME":                   filepath.Join(stateDir, "home"),
		"USERPROFILE":            filepath.Join(stateDir, "home"),
	}
	settings := lookup("DMCODE_SETTINGS_PATH")
	if settings == "" {
		if home := lookup("HOME"); home != "" {
			settings = filepath.Join(home, ".dmcode", "settings.json")
		} else if profile := lookup("USERPROFILE"); profile != "" {
			settings = filepath.Join(profile, ".dmcode", "settings.json")
		}
	}
	if settings != "" {
		overrides["DMCODE_SETTINGS_PATH"] = settings
	}
	filtered := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, replaced := findKeyFold(overrides, k); replaced {
			continue
		}
		filtered = append(filtered, kv)
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		filtered = append(filtered, k+"="+overrides[k])
	}
	return filtered
}

func findKeyFold(m map[string]string, key string) (string, bool) {
	for k := range m {
		if strings.EqualFold(k, key) {
			return k, true
		}
	}
	return "", false
}
