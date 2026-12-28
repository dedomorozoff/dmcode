package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/perm"
)

func policySet(t *testing.T, body string) *perm.Set {
	t.Helper()
	p := filepath.Join(t.TempDir(), "permissions.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := perm.Load("", p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func useCommandPolicy(t *testing.T, s *perm.Set) {
	t.Helper()
	SetCommandAuthorizer(s.AuthorizeShell)
	t.Cleanup(func() { SetCommandAuthorizer(nil) })
}

func TestDetectedVerifyChecksGoThroughTheShellPolicy(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/policygate\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "x.go"), []byte("package policygate\n\nfunc X() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setTestRoot(t, root)
	policy := policySet(t, `{"rules":[{"action":"shell","resource":"go test*","effect":"deny"}]}`)
	useCommandPolicy(t, policy)

	res, err := verifyTool(nil, verifyArgs{TimeoutSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Failed == 0 {
		t.Fatalf("a denied detected check reported green: %+v", res)
	}
	var found bool
	for _, c := range res.Commands {
		if c.Command != "go test ./..." {
			continue
		}
		found = true
		if c.OK {
			t.Errorf("go test ./... reported ok: %+v", c)
		}
		if !strings.Contains(c.Note, "permission denied") || !strings.Contains(c.Note, "go test") {
			t.Errorf("the refusal note does not name the rule and command: %q", c.Note)
		}
		if c.Output != "" || c.ErrorExcerpt != "" {
			t.Errorf("a denied check ran anyway: %+v", c)
		}
	}
	if !found {
		t.Fatalf("go test ./... was not among the detected checks: %+v", res)
	}
	if policy.Denials() != 1 {
		t.Errorf("denials = %d, want 1", policy.Denials())
	}
}

func TestExplicitVerifyCommandIsNotCheckedTwice(t *testing.T) {
	root := t.TempDir()
	setTestRoot(t, root)
	calls := 0
	SetCommandAuthorizer(func(_ context.Context, _, _ string) map[string]any {
		calls++
		return nil
	})
	t.Cleanup(func() { SetCommandAuthorizer(nil) })
	// The explicit command is checked by the perm decorator around the tool;
	// verifyTool promises not to ask the policy a second time for it.
	_, err := verifyTool(nil, verifyArgs{Command: "echo explicit", TimeoutSeconds: 10})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Errorf("the explicit verify command was checked %d extra times", calls)
	}
}

func TestAutoVerifyRespectsTheShellPolicy(t *testing.T) {
	autoVerifyProject(t)
	setAutoVerify(t, "always")
	policy := policySet(t, `{"rules":[{"action":"shell","resource":"go vet*","effect":"deny"}]}`)
	useCommandPolicy(t, policy)

	res, err := editFileCtx(t.Context(), editFileArgs{Path: "note.txt", OldString: "one", NewString: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoVerify == nil {
		t.Fatalf("auto_verify=always carried no result: %+v", res)
	}
	if res.AutoVerify.OK {
		t.Errorf("a denied auto-verify check reported green: %+v", res.AutoVerify)
	}
	var found bool
	for _, c := range res.AutoVerify.Commands {
		if c.Command != "go vet ./..." {
			continue
		}
		found = true
		if c.OK {
			t.Errorf("go vet ./... reported ok: %+v", c)
		}
		if !strings.Contains(c.Note, "permission denied") {
			t.Errorf("the refusal note does not name the rule: %q", c.Note)
		}
		if c.Output != "" || c.ErrorExcerpt != "" {
			t.Errorf("a denied auto-verify check ran anyway: %+v", c)
		}
	}
	if !found {
		t.Fatalf("go vet ./... was not among the auto-verify checks: %+v", res.AutoVerify)
	}
	if policy.Denials() != 1 {
		t.Errorf("denials = %d, want 1", policy.Denials())
	}
}

func TestAutoVerifyAskPostureWithoutApproverRefuses(t *testing.T) {
	autoVerifyProject(t)
	setAutoVerify(t, "always")
	policy, err := perm.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	policy.SetPosture(perm.PostureAutoEdit)
	useCommandPolicy(t, policy)

	res, err := writeFileCtx(t.Context(), writeFileArgs{Path: "note.txt", Content: "three\n"})
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoVerify == nil || res.AutoVerify.OK {
		t.Fatalf("auto-edit auto-verify should refuse with no approver: %+v", res.AutoVerify)
	}
	if got := res.AutoVerify.Commands[0].Note; !strings.Contains(got, "no interface") {
		t.Errorf("note = %q, want the headless refusal", got)
	}
	if policy.Denials() != 1 {
		t.Errorf("denials = %d, want 1", policy.Denials())
	}
}
