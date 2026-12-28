package ui

import (
	"strings"

	"github.com/dedomorozoff/dmcode/internal/hooks"
	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// appendHookOutcome puts a lifecycle hook's verdict in the transcript. Notes,
// a block and extra context are all visible facts about the session, and a hook
// that silently spoke to the model would be indistinguishable from nothing.
func (m *uiModel) appendHookOutcome(event string, out hooks.Outcome) {
	if out.Deny {
		reason := strings.TrimSpace(out.Reason)
		if reason == "" {
			reason = i18n.T("a hook refused")
		}
		m.history = append(m.history, line{kindSys, event + ": " + i18n.T("hook blocked: ") + reason})
	}
	for _, n := range out.Notes {
		m.history = append(m.history, line{kindSys, event + ": " + i18n.T("hook: ") + n})
	}
	if c := strings.TrimSpace(out.Context); c != "" {
		m.history = append(m.history, line{kindSys, event + ": " + i18n.T("hook context: ") + c})
	}
	if out.Deny || len(out.Notes) > 0 || strings.TrimSpace(out.Context) != "" {
		m.historyDirty = true
		m.followVP()
	}
}

// syncHooksSession keeps the payload's session_id in step with the active
// session when /new or /sessions changes it.
func (m *uiModel) syncHooksSession() {
	if m.hooks != nil {
		m.hooks.SetSessionID(m.sessionID)
	}
}
