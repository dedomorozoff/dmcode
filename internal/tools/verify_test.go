package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyRunsTheProjectsOwnChecksAndReportsTheFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/vtest\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "x_test.go"), []byte("package vtest\nimport \"testing\"\nfunc TestFails(t *testing.T) { t.Fatal(\"expected 1 got 2\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setTestRoot(t, root)
	res, err := verifyTool(nil, verifyArgs{TimeoutSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Failed == 0 {
		t.Fatalf("a failing project verified green: %+v", res)
	}
	var found bool
	for _, c := range res.Commands {
		if c.Command == "go test ./..." {
			found = true
			if c.OK {
				t.Errorf("go test reported ok: %+v", c)
			}
			if !strings.Contains(c.ErrorExcerpt, "FAIL") && !strings.Contains(c.ErrorExcerpt, "expected 1 got 2") {
				t.Errorf("the excerpt does not name the failure: %q", c.ErrorExcerpt)
			}
		}
	}
	if !found {
		t.Errorf("go test ./... was not among the detected checks: %+v", res.Commands)
	}
}
