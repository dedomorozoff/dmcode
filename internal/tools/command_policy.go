package tools

import (
	"context"
	"strings"
	"sync"
)

// CommandAuthorizer is the policy hook main installs so a command a tool
// chooses for itself — a detected verify check or an auto_verify check — is
// judged by the same rules as an explicit run_command or verify call. It
// returns nil when the command may run, or the refusal map the permission
// decorator would have returned.
type CommandAuthorizer func(ctx context.Context, tool, command string) map[string]any

var (
	commandPolicyMu   sync.RWMutex
	commandAuthorizer CommandAuthorizer
)

// SetCommandAuthorizer installs the session's policy check for implicitly
// chosen commands. main wires it to (*perm.Set).AuthorizeShell; tests can
// install a fake and restore the previous value with t.Cleanup.
func SetCommandAuthorizer(fn CommandAuthorizer) {
	commandPolicyMu.Lock()
	commandAuthorizer = fn
	commandPolicyMu.Unlock()
}

// commandRefusal asks the installed authorizer about one command and turns a
// refusal into the note the verify result carries. A nil authorizer means no
// policy was wired (unit tests of the tools alone), which is an allow.
func commandRefusal(ctx context.Context, tool, command string) string {
	commandPolicyMu.RLock()
	fn := commandAuthorizer
	commandPolicyMu.RUnlock()
	if fn == nil {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	refused := fn(ctx, tool, command)
	if len(refused) == 0 {
		return ""
	}
	reason, _ := refused["denied"].(string)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "refused by the user's permission policy"
	}
	if what, _ := refused["what_to_do"].(string); strings.TrimSpace(what) != "" {
		reason += " — " + strings.TrimSpace(what)
	}
	return reason
}
