package tools

import (
	"strings"
	"testing"

	"github.com/dedomorozoff/dmcode/internal/redact"
)

// TestRunCommandRedactsASecretItEchoed: the key dmcode knows (from
// settings.json or a secret-named environment variable) must not come back in
// a command's output — the model reads that result, and the transcript and
// export are built from it.
func TestRunCommandRedactsASecretItEchoed(t *testing.T) {
	redact.Reset()
	t.Cleanup(redact.Reset)
	redact.Register("settings-key-123456")
	res, err := runCommand(nil, runCommandArgs{Command: "echo settings-key-123456"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "settings-key-123456") {
		t.Errorf("the secret came back in run_command output: %q", res.Output)
	}
	if !strings.Contains(res.Output, redact.Marker) {
		t.Errorf("the redacted output carries no marker: %q", res.Output)
	}
}

// TestRunCommandReportsANonZeroExitCode: the audit log records the exit code,
// so the result the audit layer sees must carry it.
func TestRunCommandReportsANonZeroExitCode(t *testing.T) {
	res, err := runCommand(nil, runCommandArgs{Command: "exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Errorf("a failing command reported exit code 0: %+v", res)
	}
}
