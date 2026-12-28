package ui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// showAudit prints the newest entries of this session's local audit journal in
// the transcript. The journal never leaves the machine; this is the one view of
// it the user has without opening the file.
func (m *uiModel) showAudit(arg string) {
	n := 20
	if s := strings.TrimSpace(arg); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 {
			m.statusText = i18n.T("usage: /audit [n]")
			return
		}
		n = v
	}
	records, err := audit.Tail(m.sessionID, n)
	if err != nil {
		m.statusText = i18n.T("could not read the audit log: ") + err.Error()
		return
	}
	if len(records) == 0 {
		m.history = append(m.history, line{kindSys, i18n.T("no audit entries for this session")})
		m.historyDirty = true
		m.followVP()
		return
	}
	m.history = append(m.history, line{kindSys, fmt.Sprintf("- %s: %d -", i18n.T("audit"), len(records))})
	for _, r := range records {
		m.history = append(m.history, line{kindSys, formatAuditRecord(r)})
	}
	m.historyDirty = true
	m.followVP()
}

// formatAuditRecord is one journal entry on one transcript row. It keeps the
// time of day to seconds, the tool, the decision, the duration and the exit
// code when there was one, and a short argument summary — enough to answer
// "what did it run and was it refused" without opening the JSONL file.
func formatAuditRecord(r audit.Record) string {
	clock := r.Time
	if t, err := time.Parse(time.RFC3339Nano, r.Time); err == nil {
		clock = t.Local().Format("15:04:05")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s  %dms", clock, r.Tool, r.Decision, r.DurationMS)
	if r.ExitCode != nil {
		fmt.Fprintf(&b, "  exit=%d", *r.ExitCode)
	}
	if len(r.Args) > 0 {
		if raw, err := json.Marshal(r.Args); err == nil {
			s := string(raw)
			if rs := []rune(s); len(rs) > 140 {
				s = string(rs[:140]) + "…"
			}
			b.WriteString("  ")
			b.WriteString(s)
		}
	}
	if r.Reason != "" {
		reason := r.Reason
		if rs := []rune(reason); len(rs) > 120 {
			reason = string(rs[:120]) + "…"
		}
		b.WriteString(" — ")
		b.WriteString(reason)
	}
	return b.String()
}
