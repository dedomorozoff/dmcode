package toolerr_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/toolerr"
)

type fakeTool struct {
	name string
	run  func() (map[string]any, error)
}

func (f *fakeTool) Name() string        { return f.name }
func (f *fakeTool) Description() string { return "fake" }
func (f *fakeTool) IsLongRunning() bool { return false }
func (f *fakeTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: f.name}
}
func (f *fakeTool) Run(agent.Context, any) (map[string]any, error) { return f.run() }

func TestClassifyNamesTheRightCategory(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"cancelled", context.Canceled, toolerr.DoNotRetry},
		{"deadline", context.DeadlineExceeded, toolerr.DoNotRetry},
		{"outside root", errors.New("x is outside the working directory: /etc"), toolerr.Permission},
		{"rule refusal", errors.New("permission denied by policy.json"), toolerr.Permission},
		{"os permission", fmt.Errorf("open file: %w", os.ErrPermission), toolerr.Permission},
		{"missing file", fmt.Errorf("read note.txt: %w", os.ErrNotExist), toolerr.FixArguments},
		{"old_string", errors.New("old_string not found"), toolerr.FixArguments},
		{"stale hash", errors.New("note.txt changed since it was read: read the file again before writing"), toolerr.FixArguments},
		{"missing path arg", errors.New("paths is required"), toolerr.FixArguments},
		{"bad regex", errors.New("invalid regex: missing )"), toolerr.FixArguments},
		{"stale index", errors.New("no usable index for this workspace: missing - call rag_index first"), toolerr.FixArguments},
		{"no language server", errors.New("no language server for .xyz: install it, or use run_command"), toolerr.DoNotRetry},
		{"timeout", errors.New("the request timed out"), toolerr.Retry},
		{"language server busy", errors.New("the language server did not answer in time; try once more later"), toolerr.Retry},
		{"unknown", errors.New("something odd happened"), toolerr.Retry},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, what := toolerr.Classify(tc.err)
			if got != tc.want {
				t.Errorf("category = %q, want %q", got, tc.want)
			}
			if what == "" {
				t.Error("no what_to_do guidance was produced")
			}
		})
	}
}

func TestClassifiedErrorIsAResultTheModelCanActOn(t *testing.T) {
	inner := &fakeTool{name: "edit_file", run: func() (map[string]any, error) {
		return nil, errors.New("old_string not found")
	}}
	wrapped, err := toolerr.WrapAll([]tool.Tool{inner})
	if err != nil {
		t.Fatal(err)
	}
	got, err := wrapped[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatalf("the error still escaped as a Go error: %v", err)
	}
	if got["error"] != "old_string not found" {
		t.Errorf("error = %v", got["error"])
	}
	if got["error_category"] != toolerr.FixArguments {
		t.Errorf("category = %v, want %s", got["error_category"], toolerr.FixArguments)
	}
	if got["what_to_do"] == "" || got["what_to_do"] == nil {
		t.Error("no what_to_do field")
	}
	if _, ok := got["do_not_retry"]; ok {
		t.Error("a fix_arguments error must not claim the call is hopeless")
	}

	// Permission and do_not_retry carry the stop flag.
	for _, err := range []error{os.ErrPermission, errors.New("no language server for .x: install it")} {
		m := toolerr.Explain(err)
		if m["do_not_retry"] != true {
			t.Errorf("%v: do_not_retry = %v, want true", err, m["do_not_retry"])
		}
	}
}

func TestASuccessfulCallPassesThroughUntouched(t *testing.T) {
	inner := &fakeTool{name: "read_file", run: func() (map[string]any, error) {
		return map[string]any{"content": "hi"}, nil
	}}
	wrapped, err := toolerr.WrapAll([]tool.Tool{inner})
	if err != nil {
		t.Fatal(err)
	}
	got, err := wrapped[0].(interface {
		Run(agent.Context, any) (map[string]any, error)
	}).Run(nil, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if got["content"] != "hi" || got["error_category"] != nil {
		t.Errorf("a successful result was changed: %v", got)
	}
}

func TestTheClassifiedToolIsWhatTheRequestCarries(t *testing.T) {
	inner := &fakeTool{name: "read_file", run: func() (map[string]any, error) { return nil, nil }}
	wrapped, err := toolerr.WrapAll([]tool.Tool{inner})
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := wrapped[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	})
	if !ok {
		t.Fatal("the wrapper does not implement ProcessRequest")
	}
	req := &model.LLMRequest{}
	if err := rp.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	filed, ok := req.Tools["read_file"]
	if !ok || filed == tool.Tool(inner) || filed != tool.Tool(wrapped[0]) {
		t.Fatalf("the request carries %v, want the classified wrapper", filed)
	}

	// Wrapping twice is wrapping once.
	again, err := toolerr.WrapAll(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if again[0] != wrapped[0] {
		t.Error("wrapping twice produced a second wrapper")
	}
}
