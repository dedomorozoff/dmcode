package ui

import (
	"fmt"
	"strings"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/trust"
)

// Trust is the workspace-trust state main hands to the interface for /trust.
// The approval callbacks re-scan and write ~/.dmcode/trust.json; they do not
// reload hooks, MCP servers or commands mid-session, because those were wired
// around one decision at start. The /trust output says so rather than letting
// the user believe the change already took effect.
type Trust struct {
	Status   trust.Status
	Findings []trust.Finding
	Root     string
	Approve  func() (trust.Decision, error)
	Revoke   func() error
}

func (t Trust) empty() bool {
	return t.Status == "" && len(t.Findings) == 0 && t.Approve == nil && t.Revoke == nil
}

// showTrust prints the current trust decision and the executable configuration
// it covers. With an argument it changes the stored decision; both changes say
// that a restart is what applies them.
func (m *uiModel) showTrust(arg string) {
	var out []string
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "trust", "approve", "yes":
		if m.trust.Approve == nil {
			out = append(out, i18n.T("workspace trust cannot be changed in this session"))
			break
		}
		d, err := m.trust.Approve()
		if err != nil {
			out = append(out, fmt.Sprintf(i18n.T("could not save trust: %v"), err))
			break
		}
		m.trust.Status = d.Status
		m.trust.Findings = d.Findings
		out = append(out, i18n.T("workspace trusted — restart dmcode to load its hooks, MCP servers and executable commands"))
	case "revoke", "off", "untrust":
		if m.trust.Revoke == nil {
			out = append(out, i18n.T("workspace trust cannot be changed in this session"))
			break
		}
		if err := m.trust.Revoke(); err != nil {
			out = append(out, fmt.Sprintf(i18n.T("could not revoke trust: %v"), err))
			break
		}
		m.trust.Status = trust.Untrusted
		out = append(out, i18n.T("workspace trust revoked — restart dmcode to unload its hooks, MCP servers and executable commands"))
	case "":
		status := m.trust.Status
		if status == "" {
			status = trust.Trusted
		}
		out = append(out, fmt.Sprintf(i18n.T("workspace trust: %s (--no-project-config disables project config; /trust trust or /trust revoke changes the saved decision)"), status))
		if len(m.trust.Findings) == 0 {
			out = append(out, i18n.T("no executable project configuration found"))
		}
		for _, f := range m.trust.Findings {
			out = append(out, fmt.Sprintf("· [%s] %s — %s", f.Kind, f.Path, f.Detail))
		}
	default:
		out = append(out, i18n.T("usage: /trust, /trust trust, /trust revoke"))
	}
	for _, s := range out {
		m.history = append(m.history, line{kindSys, s})
	}
	m.historyDirty = true
	m.followVP()
}
