package eval

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTask(t *testing.T, suiteDir, id, taskJSON string, files map[string]string) string {
	t.Helper()
	taskDir := filepath.Join(suiteDir, "tasks", id)
	writeFile(t, filepath.Join(taskDir, "task.json"), taskJSON)
	for name, content := range files {
		writeFile(t, filepath.Join(taskDir, "fixture", filepath.FromSlash(name)), content)
	}
	return taskDir
}

const sumFixtureGoMod = "module example.com/eval/sum\n\ngo 1.21\n"

func TestLoadTaskDefaultsAndValidation(t *testing.T) {
	dir := t.TempDir()
	taskFile := filepath.Join(dir, "task.json")
	writeFile(t, taskFile, `{"prompt":"  fix it  ","budget":{"max_turns":3,"timeout_seconds":9},"checks":[{"command":" go test ./... "}]}`)
	writeFile(t, filepath.Join(dir, "fixture", "go.mod"), sumFixtureGoMod)

	task, err := LoadTask(taskFile)
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != filepath.Base(dir) {
		t.Errorf("ID = %q, want directory name %q", task.ID, filepath.Base(dir))
	}
	if task.Prompt != "fix it" {
		t.Errorf("Prompt = %q, want trimmed", task.Prompt)
	}
	if len(task.Checks) != 1 || task.Checks[0].Name != "go test ./..." || task.Checks[0].Command != "go test ./..." {
		t.Errorf("check defaults not applied: %+v", task.Checks)
	}
	if task.Checks[0].TimeoutSeconds != 120 {
		t.Errorf("check timeout = %d, want 120", task.Checks[0].TimeoutSeconds)
	}
	if task.FixtureDir() != filepath.Join(dir, "fixture") {
		t.Errorf("FixtureDir = %q", task.FixtureDir())
	}

	cases := map[string]string{
		"missing prompt":    `{"budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"go test"}]}`,
		"missing max turns": `{"prompt":"x","budget":{"timeout_seconds":1},"checks":[{"command":"go test"}]}`,
		"missing timeout":   `{"prompt":"x","budget":{"max_turns":1},"checks":[{"command":"go test"}]}`,
		"missing checks":    `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":1}}`,
		"empty command":     `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"  "}]}`,
		"bad json":          `{`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			bad := filepath.Join(t.TempDir(), "task.json")
			writeFile(t, bad, body)
			writeFile(t, filepath.Join(filepath.Dir(bad), "fixture", "go.mod"), sumFixtureGoMod)
			if _, err := LoadTask(bad); err == nil {
				t.Fatalf("LoadTask accepted %s", name)
			}
		})
	}

	t.Run("missing fixture", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "task.json")
		writeFile(t, bad, `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"go test"}]}`)
		if _, err := LoadTask(bad); err == nil {
			t.Fatal("LoadTask accepted a task with no fixture directory")
		}
	})
}

func TestDiscoverSortsAndRejectsDuplicates(t *testing.T) {
	suite := t.TempDir()
	body := `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"go test"}]}`
	writeTask(t, suite, "zeta", body, map[string]string{"go.mod": sumFixtureGoMod})
	writeTask(t, suite, "alpha", body, map[string]string{"go.mod": sumFixtureGoMod})
	writeTask(t, suite, "dup", `{"id":"alpha","prompt":"x","budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"go test"}]}`, map[string]string{"go.mod": sumFixtureGoMod})
	writeFile(t, filepath.Join(suite, "tasks", "not-a-task", "README.md"), "ignored")

	tasks, err := Discover(suite)
	if err == nil {
		t.Fatalf("Discover accepted duplicate ids: %+v", tasks)
	}
	if !strings.Contains(err.Error(), "duplicate task id") {
		t.Fatalf("error = %v, want duplicate id", err)
	}

	if err := os.RemoveAll(filepath.Join(suite, "tasks", "dup")); err != nil {
		t.Fatal(err)
	}
	tasks, err = Discover(suite)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].ID != "alpha" || tasks[1].ID != "zeta" {
		t.Fatalf("tasks = %+v, want alpha then zeta", tasks)
	}
}

func TestRunSuitePassesWritesResultAndMeasuresDiff(t *testing.T) {
	suite := t.TempDir()
	writeTask(t, suite, "fix-sum", `{
		"title":"Fix sum",
		"prompt":"fix Sum",
		"budget":{"max_turns":4,"timeout_seconds":30},
		"checks":[{"name":"go test","command":"go test ./..."}]
	}`, map[string]string{
		"go.mod":      sumFixtureGoMod,
		"sum.go":      "package sum\n\nfunc Sum(v []int) int {\n\ttotal := 0\n\tfor i := 0; i < len(v)-1; i++ {\n\t\ttotal += v[i]\n\t}\n\treturn total\n}\n",
		"sum_test.go": "package sum\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif got := Sum([]int{1, 2, 3}); got != 6 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}\n",
	})

	var seen AgentInput
	runner := func(ctx context.Context, in AgentInput) AgentOutcome {
		seen = in
		if in.Task.Prompt != "fix Sum" {
			t.Errorf("prompt = %q", in.Task.Prompt)
		}
		if in.Budget.MaxTurns != 4 {
			t.Errorf("max turns = %d", in.Budget.MaxTurns)
		}
		if filepath.Clean(in.WorkDir) == filepath.Clean(in.Task.FixtureDir()) {
			t.Errorf("runner received the fixture directory, not a copy: %s", in.WorkDir)
		}
		if _, err := os.Stat(in.StateDir); err != nil {
			t.Errorf("state dir not prepared: %v", err)
		}
		if rel, err := filepath.Rel(in.WorkDir, in.StateDir); err == nil && !strings.HasPrefix(rel, "..") {
			t.Errorf("state dir %s is inside work dir %s", in.StateDir, in.WorkDir)
		}
		writeFile(t, filepath.Join(in.WorkDir, "sum.go"), "package sum\n\nfunc Sum(v []int) int {\n\ttotal := 0\n\tfor _, n := range v {\n\t\ttotal += n\n\t}\n\treturn total\n}\n")
		return AgentOutcome{Model: "test-model", Calls: 3, PromptTokens: 100, CompletionTokens: 20, Answer: "fixed"}
	}

	now := time.Date(2026, 12, 29, 10, 11, 12, 0, time.UTC)
	resDir := filepath.Join(t.TempDir(), "results")
	res, err := RunSuite(context.Background(), suite, Options{
		Runner:    runner,
		ResultDir: resDir,
		Commit:    "abc1234",
		Now:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Pass || res.Total != 1 || res.Passed != 1 || res.Failed != 0 {
		t.Fatalf("suite result = %+v", res)
	}
	if res.Model != "test-model" || res.Commit != "abc1234" || res.Date != "2026-12-29T10:11:12Z" {
		t.Errorf("suite metadata = %+v", res)
	}
	tr := res.Tasks[0]
	if !tr.Pass || tr.Calls != 3 || tr.PromptTokens != 100 || tr.CompletionTokens != 20 || tr.TotalTokens != 120 {
		t.Errorf("task metrics = %+v", tr)
	}
	if tr.ChecksRun != 1 || tr.ChecksPassed != 1 || len(tr.Checks) != 1 || !tr.Checks[0].Pass {
		t.Errorf("checks = %+v", tr.Checks)
	}
	if tr.Diff.Files != 1 || tr.Diff.Added == 0 || tr.Diff.Removed == 0 {
		t.Errorf("diff = %+v, want one changed file with added and removed lines", tr.Diff)
	}
	if tr.Output != "" {
		t.Errorf("passing task kept failure output: %q", tr.Output)
	}
	if filepath.Base(seen.WorkDir) != "work" {
		t.Errorf("work dir = %s", seen.WorkDir)
	}
	wantFile := filepath.Join(resDir, "2026-12-29-101112Z-abc1234-test-model.json")
	if res.ResultFile != wantFile {
		t.Errorf("result file = %q, want %q", res.ResultFile, wantFile)
	}
	raw, err := os.ReadFile(wantFile)
	if err != nil {
		t.Fatal(err)
	}
	var decoded SuiteResult
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.Pass || decoded.Commit != "abc1234" || len(decoded.Tasks) != 1 || decoded.Tasks[0].ID != "fix-sum" {
		t.Errorf("decoded result = %+v", decoded)
	}
	if !strings.Contains(string(raw), `"model": "test-model"`) {
		t.Errorf("result file has no model:\n%s", raw)
	}
}

func TestRunSuiteFailsOnCheckAndKeepsAnswer(t *testing.T) {
	suite := t.TempDir()
	writeTask(t, suite, "fix-sum", `{
		"prompt":"fix Sum",
		"budget":{"max_turns":2,"timeout_seconds":30},
		"checks":[{"name":"go test","command":"go test ./..."}]
	}`, map[string]string{
		"go.mod":      sumFixtureGoMod,
		"sum.go":      "package sum\n\nfunc Sum(v []int) int { return 0 }\n",
		"sum_test.go": "package sum\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif got := Sum([]int{1, 2, 3}); got != 6 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}\n",
	})

	res, err := RunSuite(context.Background(), suite, Options{
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			return AgentOutcome{Model: "test-model", Calls: 1, Answer: "I could not fix it"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pass || res.Failed != 1 || res.Passed != 0 || res.ResultFile != "" {
		t.Fatalf("suite result = %+v", res)
	}
	tr := res.Tasks[0]
	if tr.Pass || tr.ChecksPassed != 0 || tr.ChecksRun != 1 {
		t.Errorf("task = %+v", tr)
	}
	if tr.Checks[0].ExitCode == 0 || tr.Checks[0].Pass || !strings.Contains(tr.Checks[0].Output, "FAIL") {
		t.Errorf("failed check = %+v", tr.Checks[0])
	}
	if !strings.Contains(tr.Output, "I could not fix it") {
		t.Errorf("failed answer lost: %q", tr.Output)
	}
}

func TestRunSuiteRunnerErrorFailsEvenWhenChecksPass(t *testing.T) {
	suite := t.TempDir()
	writeTask(t, suite, "fix-sum", `{
		"prompt":"fix Sum",
		"budget":{"max_turns":2,"timeout_seconds":30},
		"checks":[{"name":"go test","command":"go test ./..."}]
	}`, map[string]string{
		"go.mod":      sumFixtureGoMod,
		"sum.go":      "package sum\n\nfunc Sum(v []int) int { return 0 }\n",
		"sum_test.go": "package sum\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif got := Sum([]int{1, 2, 3}); got != 6 {\n\t\tt.Fatalf(\"got %d\", got)\n\t}\n}\n",
	})
	res, err := RunSuite(context.Background(), suite, Options{
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			writeFile(t, filepath.Join(in.WorkDir, "sum.go"), "package sum\n\nfunc Sum(v []int) int { total := 0; for _, n := range v { total += n }; return total }\n")
			return AgentOutcome{Model: "test-model", Answer: "done", Err: errors.New("model stream failed")}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tr := res.Tasks[0]
	if tr.Pass || res.Pass {
		t.Fatalf("task passed despite runner error: %+v", tr)
	}
	if !strings.Contains(tr.Error, "model stream failed") {
		t.Errorf("error = %q", tr.Error)
	}
	if tr.ChecksPassed != 1 || len(tr.Checks) != 1 || !tr.Checks[0].Pass {
		t.Errorf("checks should still run and pass: %+v", tr.Checks)
	}
	if tr.Output != "done" {
		t.Errorf("answer missing on failed task: %q", tr.Output)
	}
}

func TestRunSuiteTimeoutMarksBudgetExceeded(t *testing.T) {
	suite := t.TempDir()
	writeTask(t, suite, "slow", `{
		"prompt":"wait",
		"budget":{"max_turns":2,"timeout_seconds":1},
		"checks":[{"name":"ok","command":"go version"}]
	}`, map[string]string{"go.mod": sumFixtureGoMod})
	res, err := RunSuite(context.Background(), suite, Options{
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			<-ctx.Done()
			return AgentOutcome{Model: "test-model"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tr := res.Tasks[0]
	if tr.Pass {
		t.Fatalf("timed out task passed: %+v", tr)
	}
	if !strings.Contains(tr.Error, "budget exceeded") {
		t.Errorf("error = %q, want budget exceeded", tr.Error)
	}
	if tr.ChecksRun != 1 || tr.ChecksPassed != 1 {
		t.Errorf("checks after timeout = %+v", tr.Checks)
	}
}

func TestRunSuiteLeavesFixtureUntouchedAndCopiesFresh(t *testing.T) {
	suite := t.TempDir()
	taskDir := writeTask(t, suite, "mutate", `{
		"prompt":"mutate",
		"budget":{"max_turns":2,"timeout_seconds":30},
		"checks":[{"name":"ok","command":"go version"}]
	}`, map[string]string{"go.mod": sumFixtureGoMod, "note.txt": "original\n"})

	var firstWork, firstState string
	res, err := RunSuite(context.Background(), suite, Options{
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			if firstWork == "" {
				firstWork = in.WorkDir
				firstState = in.StateDir
			}
			data, err := os.ReadFile(filepath.Join(in.WorkDir, "note.txt"))
			if err != nil {
				t.Errorf("note missing in work dir: %v", err)
			}
			if string(data) != "original\n" {
				t.Errorf("task saw non-pristine fixture: %q", data)
			}
			writeFile(t, filepath.Join(in.WorkDir, "note.txt"), "changed\n")
			writeFile(t, filepath.Join(in.WorkDir, "extra.txt"), "new\n")
			return AgentOutcome{Model: "m"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if tr := res.Tasks[0]; !tr.Pass || tr.Diff.Files != 2 || tr.Diff.Added == 0 || tr.Diff.Removed != 1 {
		t.Fatalf("task result = %+v", tr)
	}
	orig, err := os.ReadFile(filepath.Join(taskDir, "fixture", "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(orig) != "original\n" {
		t.Errorf("fixture was modified: %q", orig)
	}
	if _, err := os.Stat(firstWork); !os.IsNotExist(err) {
		t.Errorf("work dir %s still exists after run: %v", firstWork, err)
	}
	if _, err := os.Stat(firstState); !os.IsNotExist(err) {
		t.Errorf("state dir %s still exists after run: %v", firstState, err)
	}

	// A second run gets a fresh copy of the fixture, not the first run's edits.
	secondWork := ""
	res, err = RunSuite(context.Background(), suite, Options{
		TaskID: "mutate",
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			secondWork = in.WorkDir
			writeFile(t, filepath.Join(in.WorkDir, "note.txt"), "changed\n")
			return AgentOutcome{Model: "m"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if secondWork == "" || secondWork == firstWork {
		t.Errorf("work dirs = %q and %q, want distinct temp dirs", firstWork, secondWork)
	}
}

func TestRunSuitePacesTasksWhenDelayIsSet(t *testing.T) {
	suite := t.TempDir()
	body := `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":30},"checks":[{"name":"ok","command":"go version"}]}`
	writeTask(t, suite, "a", body, map[string]string{"go.mod": sumFixtureGoMod})
	writeTask(t, suite, "b", body, map[string]string{"go.mod": sumFixtureGoMod})

	var starts []time.Time
	res, err := RunSuite(context.Background(), suite, Options{
		Delay: 80 * time.Millisecond,
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome {
			starts = append(starts, time.Now())
			return AgentOutcome{Model: "m"}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 2 || len(starts) != 2 {
		t.Fatalf("tasks = %d, starts = %d", len(res.Tasks), len(starts))
	}
	if gap := starts[1].Sub(starts[0]); gap < 75*time.Millisecond {
		t.Errorf("tasks started %v apart, want the configured delay", gap)
	}
}

func TestRunSuiteUnknownTaskFilter(t *testing.T) {
	suite := t.TempDir()
	writeTask(t, suite, "one", `{"prompt":"x","budget":{"max_turns":1,"timeout_seconds":1},"checks":[{"command":"go version"}]}`, map[string]string{"go.mod": sumFixtureGoMod})
	_, err := RunSuite(context.Background(), suite, Options{
		Runner: func(ctx context.Context, in AgentInput) AgentOutcome { return AgentOutcome{} },
		TaskID: "missing",
	})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v, want task not found", err)
	}
}

func TestDiffSnapshots(t *testing.T) {
	before := map[string]fileSnap{
		"same.txt":   {data: []byte("a\nb\n")},
		"change.txt": {data: []byte("one\ntwo\nthree\n")},
		"gone.txt":   {data: []byte("bye\n")},
		"bin.dat":    {data: []byte{0, 1, 2}, binary: true},
	}
	after := map[string]fileSnap{
		"same.txt":   {data: []byte("a\nb\n")},
		"change.txt": {data: []byte("one\nTWO\nthree\nfour\n")},
		"new.txt":    {data: []byte("hi\nthere")},
		"bin.dat":    {data: []byte{0, 9}, binary: true},
	}
	stats := diffSnapshots(before, after)
	if stats.Files != 4 {
		t.Errorf("files = %d, want 4 (change, gone, new, bin)", stats.Files)
	}
	if stats.Added != 5 || stats.Removed != 3 {
		t.Errorf("added/removed = %d/%d, want 5/3", stats.Added, stats.Removed)
	}
}

func TestIsolatedEnv(t *testing.T) {
	stateDir := t.TempDir()
	base := []string{
		"PATH=/bin",
		"OPENAI_API_KEY=secret",
		"DMCODE_MODEL=model-from-env",
		"DMCODE_SESSIONS_DIR=/real/sessions",
		"HOME=/real/home",
		"USERPROFILE=C:\\real\\home",
		"MALFORMED",
	}
	env := isolatedEnv(base, stateDir)
	got := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Errorf("malformed env entry survived: %q", kv)
			continue
		}
		if _, dup := got[strings.ToUpper(k)]; dup {
			t.Errorf("duplicate env key %q", k)
		}
		got[strings.ToUpper(k)] = v
	}
	if got["PATH"] != "/bin" || got["OPENAI_API_KEY"] != "secret" || got["DMCODE_MODEL"] != "model-from-env" {
		t.Errorf("ordinary env lost: %v", got)
	}
	if got["DMCODE_SESSIONS_DIR"] != filepath.Join(stateDir, "sessions") {
		t.Errorf("DMCODE_SESSIONS_DIR = %q", got["DMCODE_SESSIONS_DIR"])
	}
	if got["HOME"] != filepath.Join(stateDir, "home") || got["USERPROFILE"] != filepath.Join(stateDir, "home") {
		t.Errorf("HOME/USERPROFILE not isolated: %q / %q", got["HOME"], got["USERPROFILE"])
	}
	wantSettings := filepath.Join("/real/home", ".dmcode", "settings.json")
	if got["DMCODE_SETTINGS_PATH"] != wantSettings {
		t.Errorf("DMCODE_SETTINGS_PATH = %q, want %q", got["DMCODE_SETTINGS_PATH"], wantSettings)
	}
	for _, key := range []string{"DMCODE_CHECKPOINTS_DIR", "DMCODE_RAG_DIR", "DMCODE_AUDIT_DIR", "DMCODE_TRUST_FILE"} {
		if !strings.HasPrefix(got[key], stateDir) {
			t.Errorf("%s = %q, want under %s", key, got[key], stateDir)
		}
	}

	// An explicit settings path wins over the home-derived one.
	explicit := "/custom/settings.json"
	env = isolatedEnv(append(base, "DMCODE_SETTINGS_PATH="+explicit), stateDir)
	found := ""
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "DMCODE_SETTINGS_PATH=") {
			found = kv[len("DMCODE_SETTINGS_PATH="):]
		}
	}
	if found != explicit {
		t.Errorf("explicit DMCODE_SETTINGS_PATH = %q, want %q", found, explicit)
	}
}

func TestParseHeadlessJSON(t *testing.T) {
	payload, err := parseHeadlessJSON([]byte(`{"result":"ok","model":"m","calls":2,"usage":{"prompt_tokens":7,"completion_tokens":3},"error":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if payload.Result != "ok" || payload.Model != "m" || payload.Calls != 2 || payload.Usage.PromptTokens != 7 || payload.Usage.CompletionTokens != 3 {
		t.Errorf("payload = %+v", payload)
	}

	payload, err = parseHeadlessJSON([]byte("warning: something\n{\"result\":\"late\",\"error\":\"boom\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if payload.Result != "late" || payload.Error != "boom" {
		t.Errorf("payload after warning = %+v", payload)
	}

	for _, raw := range []string{"", "  \n", "not json", `{"result":`} {
		if _, err := parseHeadlessJSON([]byte(raw)); err == nil {
			t.Errorf("parseHeadlessJSON(%q) succeeded", raw)
		}
	}
}

func TestBinaryRunnerDrivesBinaryWithIsolatedState(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build the fake binary")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	logPath := filepath.Join(dir, "args.json")
	helper := `package main

import (
	"encoding/json"
	"os"
)

type record struct {
	Args []string ` + "`json:\"args\"`" + `
	Env  map[string]string ` + "`json:\"env\"`" + `
}

func main() {
	rec := record{Args: os.Args[1:], Env: map[string]string{}}
	for _, k := range []string{"DMCODE_SESSIONS_DIR", "DMCODE_CHECKPOINTS_DIR", "DMCODE_RAG_DIR", "DMCODE_AUDIT_DIR", "DMCODE_TRUST_FILE", "DMCODE_SETTINGS_PATH", "HOME", "USERPROFILE", "DMCODE_MODEL", "EVAL_HELPER_LOG"} {
		rec.Env[k] = os.Getenv(k)
	}
	data, _ := json.Marshal(rec)
	_ = os.WriteFile(os.Getenv("EVAL_HELPER_LOG"), data, 0o644)
	switch os.Getenv("EVAL_HELPER_MODE") {
	case "badjson":
		_, _ = os.Stdout.WriteString("not-json")
		_, _ = os.Stderr.WriteString("helper stderr")
		os.Exit(3)
	case "jsonerror":
		_, _ = os.Stdout.WriteString("{\"result\":\"partial\",\"model\":\"m\",\"calls\":1,\"error\":\"endpoint refused\"}")
		os.Exit(1)
	default:
		_, _ = os.Stdout.WriteString("{\"result\":\"done\",\"model\":\"fake-model\",\"calls\":2,\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":4}}")
	}
}
`
	writeFile(t, src, helper)
	bin := filepath.Join(dir, "fakebin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "main.go")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake binary: %v\n%s", err, out)
	}
	workDir := filepath.Join(dir, "work")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + filepath.Join(dir, "realhome"),
		"USERPROFILE=" + filepath.Join(dir, "realhome"),
		"DMCODE_SETTINGS_PATH=" + filepath.Join(dir, "real-settings.json"),
		"DMCODE_SESSIONS_DIR=" + filepath.Join(dir, "real-sessions"),
		"DMCODE_MODEL=from-env",
		"EVAL_HELPER_LOG=" + logPath,
	}

	runner := BinaryRunner(bin, baseEnv)
	out := runner(context.Background(), AgentInput{
		Task:     Task{Prompt: "fix the thing"},
		WorkDir:  workDir,
		StateDir: stateDir,
		Budget:   Budget{MaxTurns: 7, TimeoutSeconds: 5},
	})
	if out.Err != nil {
		t.Fatalf("runner error: %v", out.Err)
	}
	if out.Model != "fake-model" || out.Calls != 2 || out.PromptTokens != 11 || out.CompletionTokens != 4 || out.Answer != "done" {
		t.Errorf("outcome = %+v", out)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(rec.Args, "\x00")
	for _, want := range []string{"-C\x00" + workDir, "-p\x00fix the thing", "--output-format\x00json", "--mode\x00act", "--no-project-config", "--max-turns\x007"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q do not contain %q", rec.Args, want)
		}
	}
	if rec.Env["DMCODE_SESSIONS_DIR"] == "" || strings.HasPrefix(rec.Env["DMCODE_SESSIONS_DIR"], filepath.Join(dir, "real-sessions")) {
		t.Errorf("child sessions dir not isolated: %q", rec.Env["DMCODE_SESSIONS_DIR"])
	}
	if rec.Env["DMCODE_SETTINGS_PATH"] != filepath.Join(dir, "real-settings.json") {
		t.Errorf("settings path not preserved: %q", rec.Env["DMCODE_SETTINGS_PATH"])
	}
	if rec.Env["DMCODE_MODEL"] != "from-env" {
		t.Errorf("DMCODE_MODEL = %q", rec.Env["DMCODE_MODEL"])
	}
	if rec.Env["HOME"] == filepath.Join(dir, "realhome") || !strings.HasPrefix(rec.Env["HOME"], stateDir) {
		t.Errorf("HOME = %q, want under state dir %s", rec.Env["HOME"], stateDir)
	}

	// A JSON error is surfaced even when the process also exits non-zero.
	baseEnv = append(baseEnv, "EVAL_HELPER_MODE=jsonerror")
	out = BinaryRunner(bin, baseEnv)(context.Background(), AgentInput{
		Task: Task{Prompt: "p"}, WorkDir: workDir, StateDir: stateDir, Budget: Budget{MaxTurns: 1},
	})
	if out.Err == nil || !strings.Contains(out.Err.Error(), "endpoint refused") {
		t.Errorf("json error outcome = %+v", out)
	}
	if out.Model != "m" || out.Calls != 1 || out.Answer != "partial" {
		t.Errorf("metrics lost on error outcome: %+v", out)
	}

	// Non-JSON output is an error that names both stdout and stderr.
	baseEnv = append(baseEnv[:len(baseEnv)-1], "EVAL_HELPER_MODE=badjson")
	out = BinaryRunner(bin, baseEnv)(context.Background(), AgentInput{
		Task: Task{Prompt: "p"}, WorkDir: workDir, StateDir: stateDir, Budget: Budget{MaxTurns: 1},
	})
	if out.Err == nil || !strings.Contains(out.Err.Error(), "not the expected JSON") {
		t.Errorf("bad output error = %v", out.Err)
	}
	if !strings.Contains(out.Err.Error(), "helper stderr") {
		t.Errorf("bad output error does not mention stderr: %v", out.Err)
	}
}
