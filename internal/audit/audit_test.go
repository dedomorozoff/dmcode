package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/redact"
)

type fakeTool struct {
	name   string
	result map[string]any
	err    error
	args   any
}

func (f *fakeTool) Name() string        { return f.name }
func (f *fakeTool) Description() string { return f.name + " tool" }
func (f *fakeTool) IsLongRunning() bool { return false }
func (f *fakeTool) Declaration() *genai.FunctionDeclaration {
	return &genai.FunctionDeclaration{Name: f.name}
}
func (f *fakeTool) Run(_ agent.Context, args any) (map[string]any, error) {
	f.args = args
	return f.result, f.err
}

func tempAuditDir(t *testing.T) {
	t.Helper()
	t.Setenv(EnvDir, t.TempDir())
	redact.Reset()
	t.Cleanup(redact.Reset)
	t.Cleanup(func() { SetSession("") })
	SetSession("sess-1")
}

func TestAllowedCallIsLoggedWithMaskedArgsAndRedactedResult(t *testing.T) {
	tempAuditDir(t)
	redact.Register("super-secret-token")
	inner := &fakeTool{
		name: "run_command",
		result: map[string]any{
			"output":    "token=super-secret-token exit=0",
			"exit_code": 7,
		},
	}
	ts, err := WrapAll([]tool.Tool{inner})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ts[0].(runnable).Run(nil, map[string]any{"command": "echo super-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := got["output"].(string)
	if strings.Contains(out, "super-secret-token") {
		t.Errorf("the result returned to the caller was not redacted: %q", out)
	}
	if !strings.Contains(out, redact.Marker) {
		t.Errorf("redaction did not leave a marker: %q", out)
	}

	recs, err := Tail("sess-1", 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("tail = %v, %v; want one record", recs, err)
	}
	rec := recs[0]
	if rec.Tool != "run_command" || rec.Decision != "allow" {
		t.Errorf("record = %+v", rec)
	}
	if rec.ExitCode == nil || *rec.ExitCode != 7 {
		t.Errorf("exit code = %v, want 7", rec.ExitCode)
	}
	argsJSON, _ := json.Marshal(rec.Args)
	if strings.Contains(string(argsJSON), "super-secret-token") {
		t.Errorf("secret leaked into audit args: %s", argsJSON)
	}
	raw, err := os.ReadFile(File("sess-1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "super-secret-token") {
		t.Errorf("secret leaked into the audit file: %s", raw)
	}
	// The file has the restricted permissions the package promises. Windows
	// does not express Unix permission bits, so the check is Unix-only.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(File("sess-1")); err == nil {
			if perm := info.Mode().Perm(); perm&0o077 != 0 {
				t.Errorf("audit file mode = %o, want no group/other access", perm)
			}
		}
	}
}

func TestDeniedAndFailedCallsAreClassified(t *testing.T) {
	tempAuditDir(t)
	denied := &fakeTool{name: "run_command", result: map[string]any{
		"denied":       "refused by policy: shell",
		"do_not_retry": true,
	}}
	blocked := &fakeTool{name: "write_file", result: map[string]any{
		"blocked_by_hook": true,
		"reason":          "hook says no",
	}}
	failing := &fakeTool{name: "read_file", err: errors.New("boom")}

	for _, f := range []*fakeTool{denied, blocked, failing} {
		ts, err := WrapAll([]tool.Tool{f})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ts[0].(runnable).Run(nil, map[string]any{}); err == nil && f == failing {
			t.Fatal("the error was swallowed")
		}
	}
	recs, err := Tail("sess-1", 10)
	if err != nil || len(recs) != 3 {
		t.Fatalf("tail = %v, %v; want three records", recs, err)
	}
	want := []struct {
		tool, decision, reason string
	}{
		{"run_command", "deny", "refused by policy"},
		{"write_file", "deny", "hook says no"},
		{"read_file", "error", "boom"},
	}
	for i, w := range want {
		if recs[i].Tool != w.tool || recs[i].Decision != w.decision || !strings.Contains(recs[i].Reason, w.reason) {
			t.Errorf("record %d = %+v, want %+v", i, recs[i], w)
		}
	}
}

func TestTailReturnsTheNewestEntries(t *testing.T) {
	tempAuditDir(t)
	for i := 0; i < 5; i++ {
		_ = Append("sess-1", Record{Tool: "t", Decision: "allow", DurationMS: int64(i)})
	}
	recs, err := Tail("sess-1", 2)
	if err != nil || len(recs) != 2 {
		t.Fatalf("tail = %v, %v", recs, err)
	}
	if recs[0].DurationMS != 3 || recs[1].DurationMS != 4 {
		t.Errorf("tail order = %+v, want the last two oldest-first", recs)
	}
	empty, err := Tail("never-seen", 5)
	if err != nil || len(empty) != 0 {
		t.Errorf("a missing journal must be empty, not an error: %v %v", empty, err)
	}
}

func TestSessionNamesCannotEscapeTheAuditDirectory(t *testing.T) {
	tempAuditDir(t)
	for _, id := range []string{"../../etc/passwd", `..\..\win`, "a/b", ""} {
		file := File(id)
		if filepath.Dir(file) != Dir() {
			t.Errorf("File(%q) = %q escaped %q", id, file, Dir())
		}
	}
}

func TestTheWrapperPacksItself(t *testing.T) {
	tempAuditDir(t)
	inner := &fakeTool{name: "read_file", result: map[string]any{}}
	ts, err := WrapAll([]tool.Tool{inner})
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := ts[0].(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	})
	if !ok {
		t.Fatal("the audited tool does not implement ProcessRequest")
	}
	req := &model.LLMRequest{}
	if err := rp.ProcessRequest(nil, req); err != nil {
		t.Fatal(err)
	}
	filed, ok := req.Tools["read_file"]
	if !ok {
		t.Fatalf("the request carries no read_file: %v", req.Tools)
	}
	if filed == tool.Tool(inner) {
		t.Fatal("the request carries the unwrapped tool: audit and redaction would be skipped")
	}
}
