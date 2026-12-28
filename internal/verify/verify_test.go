package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectReadsTheProjectsOwnBuildFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/x\n")
	write(t, root, "package.json", `{"scripts":{"test":"node --test","lint":"eslint ."}}`)
	write(t, root, "Cargo.toml", "[package]\nname = \"x\"\n")
	write(t, root, "pytest.ini", "[pytest]\n")
	write(t, root, "Makefile", "test:\n\tgo test ./...\n")
	got := Detect(root)
	want := []string{"go test ./...", "go vet ./...", "npm test", "npm run lint", "cargo test", "pytest -q", "make test"}
	if len(got) != len(want) {
		t.Fatalf("Detect = %v, want %v", got, want)
	}
	for i, c := range got {
		if c.Command != want[i] {
			t.Errorf("[%d] = %q, want %q", i, c.Command, want[i])
		}
	}
}

func TestAnEmptyFolderHasNoInventedCheck(t *testing.T) {
	if got := Detect(t.TempDir()); len(got) != 0 {
		t.Errorf("a folder with no build file offered %v", got)
	}
}

func TestPlaceholderNpmTestIsNotACheck(t *testing.T) {
	root := t.TempDir()
	write(t, root, "package.json", `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`)
	if got := Detect(root); len(got) != 0 {
		t.Errorf("the npm placeholder was offered as a test: %v", got)
	}
}

func TestExcerptFindsTheFailureAndStaysBounded(t *testing.T) {
	out := strings.Repeat("ok line\n", 100) + "--- FAIL: TestThing\n    thing_test.go:12: expected 1 got 2\nFAIL\n"
	ex := Excerpt(out, 200)
	if !strings.Contains(ex, "FAIL: TestThing") || !strings.Contains(ex, "expected 1 got 2") {
		t.Errorf("the excerpt lost the failure:\n%s", ex)
	}
	if len([]rune(ex)) > 201 {
		t.Errorf("excerpt not bounded: %d runes", len([]rune(ex)))
	}
}
