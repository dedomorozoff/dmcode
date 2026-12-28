package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func autoVerifyProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/avtest\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "x.go"), []byte("package avtest\n\nfunc X() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setTestRoot(t, root)
	return root
}

func setAutoVerify(t *testing.T, mode string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(p, []byte(`{"auto_verify":"`+mode+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMCODE_SETTINGS_PATH", p)
}

func TestAutoVerifyAlwaysRunsFastChecksAfterAnEdit(t *testing.T) {
	autoVerifyProject(t)
	setAutoVerify(t, "always")
	res, err := editFileCtx(t.Context(), editFileArgs{Path: "note.txt", OldString: "one", NewString: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoVerify == nil {
		t.Fatalf("an edit with auto_verify=always carried no check result: %+v", res)
	}
	if !res.AutoVerify.OK || res.AutoVerify.Passed == 0 {
		t.Errorf("the fast check did not pass: %+v", res.AutoVerify)
	}
	found := false
	for _, c := range res.AutoVerify.Commands {
		if strings.Contains(c.Command, "go vet") {
			found = true
		}
		if c.Command == "go test ./..." {
			t.Errorf("auto_verify=always ran the heavy test suite: %+v", c)
		}
	}
	if !found {
		t.Errorf("go vet was not among the fast checks: %+v", res.AutoVerify.Commands)
	}
}

func TestAutoVerifyAskHintsInsteadOfRunning(t *testing.T) {
	autoVerifyProject(t)
	setAutoVerify(t, "ask")
	res, err := writeFileCtx(t.Context(), writeFileArgs{Path: "note.txt", Content: "three\n"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoVerify != nil {
		t.Errorf("auto_verify=ask ran checks: %+v", res.AutoVerify)
	}
	if !strings.Contains(res.AutoVerifyHint, "go vet ./...") || !strings.Contains(res.AutoVerifyHint, "verify") {
		t.Errorf("the ask hint does not name the fast check to run: %q", res.AutoVerifyHint)
	}
}

func TestAutoVerifyOffTouchesNothing(t *testing.T) {
	autoVerifyProject(t)
	setAutoVerify(t, "off")
	res, err := editFileCtx(t.Context(), editFileArgs{Path: "note.txt", OldString: "one", NewString: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoVerify != nil || res.AutoVerifyHint != "" {
		t.Errorf("auto_verify=off attached something: %+v", res)
	}
}
