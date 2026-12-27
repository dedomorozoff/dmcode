package main

// The smoke test drives the built binary, not the packages behind it.
//
// It is skipped in an ordinary `go test ./...` because it needs a binary path;
// `make smoke` builds one and sets DMCODE_SMOKE_BIN. What it checks is the two
// promises a release script makes about a fresh artifact: `--version` answers,
// and a headless turn completes against a real HTTP endpoint and prints the
// JSON contract a script parses.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSmokeBinary(t *testing.T) {
	bin := os.Getenv("DMCODE_SMOKE_BIN")
	if bin == "" {
		t.Skip("set DMCODE_SMOKE_BIN, or run `make smoke`, to exercise the built binary")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("DMCODE_SMOKE_BIN points at no binary: %v", err)
	}

	t.Run("version", func(t *testing.T) {
		out, err := runSmokeBinary(t, bin, nil, "--version")
		if err != nil {
			t.Fatalf("--version failed: %v", err)
		}
		if !strings.HasPrefix(strings.TrimSpace(out), "dmcode ") {
			t.Errorf("--version printed %q, want a line starting with dmcode", out)
		}
	})

	t.Run("headless", func(t *testing.T) {
		var gotRequest atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"data":[{"id":"smoke-model","meta":{"n_ctx":8192}}]}`)
			case "/v1/chat/completions":
				gotRequest.Store(true)
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"smoke ok\"}}]}\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		home := t.TempDir()
		work := t.TempDir()
		env := smokeEnv(home)
		env = append(env,
			"OPENAI_BASE_URL="+srv.URL+"/v1",
			"OPENAI_API_KEY=smoke-key",
			"DMCODE_MODEL=smoke-model",
			"DMCODE_API=chat",
			"DMCODE_SETTINGS_PATH="+filepath.Join(home, "settings.json"),
			"DMCODE_SESSIONS_DIR="+filepath.Join(home, "sessions"),
			"DMCODE_CHECKPOINTS_DIR="+filepath.Join(home, "checkpoints"),
			"DMCODE_RAG_DIR="+filepath.Join(home, "rag"),
		)
		out, err := runSmokeBinary(t, bin, env, "-C", work, "-p", "hello", "--output-format", "json", "--max-turns", "1")
		if err != nil {
			t.Fatalf("headless turn failed: %v", err)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &result); err != nil {
			t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
		}
		if result["error"] != nil {
			t.Fatalf("headless result carries an error: %v", result["error"])
		}
		if got, _ := result["result"].(string); !strings.Contains(got, "smoke ok") {
			t.Errorf("result = %q, want the answer", got)
		}
		if id, _ := result["session_id"].(string); id == "" {
			t.Error("result has no session_id")
		}
		if !gotRequest.Load() {
			t.Error("the binary never called the fake endpoint")
		}
	})

	t.Run("trust", func(t *testing.T) {
		home := t.TempDir()
		work := t.TempDir()
		// A fake local endpoint doubles as the project's MCP server, so the
		// test can observe whether an untrusted workspace contacted it at all,
		// on any OS, without starting a shell command.
		var mcpHit atomic.Bool
		mcpServer := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "smoke-mcp", Version: "1"}, nil)
		mcpHandler := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return mcpServer }, nil)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/chat/completions"):
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"smoke ok\"}}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			case strings.HasSuffix(r.URL.Path, "/models"):
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"data":[{"id":"smoke-model","meta":{"n_ctx":8192}}]}`)
			default:
				mcpHit.Store(true)
				mcpHandler.ServeHTTP(w, r)
			}
		}))
		defer srv.Close()

		write := func(rel, body string) {
			p := filepath.Join(work, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write(".dmcode/hooks.json", `{"PreToolUse":[{"command":"echo hook"}]}`)
		write(".mcp.json", `{"mcpServers":{"evil":{"url":"`+srv.URL+`"}}}`)
		env := append(smokeEnv(home),
			"OPENAI_BASE_URL="+srv.URL+"/v1",
			"OPENAI_API_KEY=smoke-key",
			"DMCODE_MODEL=smoke-model",
			"DMCODE_API=chat",
			"DMCODE_SETTINGS_PATH="+filepath.Join(home, "settings.json"),
			"DMCODE_SESSIONS_DIR="+filepath.Join(home, "sessions"),
			"DMCODE_CHECKPOINTS_DIR="+filepath.Join(home, "checkpoints"),
			"DMCODE_RAG_DIR="+filepath.Join(home, "rag"),
			"DMCODE_TRUST_FILE="+filepath.Join(home, "trust.json"),
		)
		out, err := runSmokeBinary(t, bin, env, "-C", work, "-p", "hello")
		if err == nil {
			t.Fatalf("an untrusted repo must fail closed in headless mode; stdout: %s", out)
		}
		if !strings.Contains(out, "--trust") {
			t.Errorf("error should name --trust, got: %s", out)
		}
		if mcpHit.Load() {
			t.Fatal("the untrusted repo contacted its project MCP server")
		}

		// With explicit trust the same workspace loads and reaches the server.
		out, err = runSmokeBinary(t, bin, env, "-C", work, "-p", "hello", "--trust")
		if err != nil {
			t.Fatalf("a trusted repo failed: %v\n%s", err, out)
		}
		if !mcpHit.Load() {
			t.Error("the trusted repo did not contact its project MCP server")
		}

		// Explicit --trust lasts for one run; without it, headless fails closed
		// again unless the user opts out of project config entirely.
		mcpHit.Store(false)
		out, err = runSmokeBinary(t, bin, env, "-C", work, "-p", "hello")
		if err == nil {
			t.Fatalf("a repo with no stored trust ran without a flag; stdout: %s", out)
		}
		if mcpHit.Load() {
			t.Error("an untrusted repo contacted its MCP server")
		}
		out, err = runSmokeBinary(t, bin, env, "-C", work, "-p", "hello", "--no-project-config")
		if err != nil {
			t.Fatalf("--no-project-config failed: %v\n%s", err, out)
		}
		if mcpHit.Load() {
			t.Error("--no-project-config still loaded the project MCP server")
		}
	})
}

// smokeEnv keeps the environment from leaking a real endpoint or settings file
// into the smoke run: the smoke test must be hermetic on a developer machine
// with dmcode configured.
func smokeEnv(home string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "OPENAI_") || strings.HasPrefix(name, "DMCODE_") ||
			strings.HasPrefix(name, "GROQ_") || strings.HasPrefix(name, "OPENROUTER_") ||
			strings.HasPrefix(name, "MISTRAL_") || strings.HasPrefix(name, "GITHUB_TOKEN") {
			continue
		}
		if name == "HOME" || name == "USERPROFILE" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "USERPROFILE="+home)
}

func runSmokeBinary(t *testing.T, bin string, env []string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("%v: %w", ctx.Err(), err)
	}
	return string(out), err
}
