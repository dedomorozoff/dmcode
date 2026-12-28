package ui

import (
	"fmt"
	"strings"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/settings"
)

// showAutoVerify reports or changes the auto_verify setting. The setting is
// global, like the theme and the language: what happens after an edit is a
// preference of the person working, not a property of one repository.
func (m *uiModel) showAutoVerify(arg string) {
	mode := strings.ToLower(strings.TrimSpace(arg))
	switch mode {
	case "":
		st, err := settings.Load()
		if err != nil {
			m.statusText = i18n.T("could not read the settings: ") + err.Error()
			return
		}
		cur := settings.NormalizeAutoVerify(st.AutoVerify)
		m.history = append(m.history, line{kindSys, fmt.Sprintf(
			i18n.T("auto verify after edits: %s (off, ask, always)"), cur)})
		m.historyDirty = true
		m.followVP()
	case settings.AutoVerifyOff, settings.AutoVerifyAsk, settings.AutoVerifyAlways:
		if err := settings.Update(func(s *settings.S) {
			s.AutoVerify = mode
		}); err != nil {
			m.statusText = i18n.T("could not save the settings: ") + err.Error()
			return
		}
		m.history = append(m.history, line{kindSys, fmt.Sprintf(
			i18n.T("auto verify after edits: %s"), mode)})
		m.historyDirty = true
		m.followVP()
	default:
		m.statusText = i18n.T("usage: /auto_verify [off|ask|always]")
	}
}
