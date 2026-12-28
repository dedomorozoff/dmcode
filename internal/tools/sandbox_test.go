package tools

import (
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/sandbox"
)

// TestAnUnenforcedSandboxSaysSoInTheResult: when a profile is active but this
// machine has no backend, run_command must not let its output look confined.
func TestAnUnenforcedSandboxSaysSoInTheResult(t *testing.T) {
	sandbox.Configure(sandbox.Workspace, false)
	t.Cleanup(func() { sandbox.Configure(sandbox.Off, false) })
	if sandbox.ActiveStatus().Enforced {
		t.Skip("this machine has a sandbox backend; covered by the sandbox package tests")
	}

	res, err := runCommand(nil, runCommandArgs{Command: "echo sandbox-probe"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "sandbox-probe") {
		t.Fatalf("the command did not run: %q", res.Output)
	}
	if !strings.Contains(res.Output, "NOT enforced") || !strings.Contains(res.Output, "unsandboxed") {
		t.Errorf("output does not say the sandbox was not enforced: %q", res.Output)
	}
}

// TestOffIsSilent: the default profile changes no output.
func TestOffIsSilent(t *testing.T) {
	sandbox.Configure(sandbox.Off, false)
	t.Cleanup(func() { sandbox.Configure(sandbox.Off, false) })
	res, err := runCommand(nil, runCommandArgs{Command: "echo plain"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "sandbox") {
		t.Errorf("off profile printed a sandbox note: %q", res.Output)
	}
}
