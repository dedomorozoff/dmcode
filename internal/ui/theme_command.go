package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/dedomorozoff/dmcode/internal/i18n"
	"github.com/dedomorozoff/dmcode/internal/theme"
)

// setTheme is /theme. An empty argument reports the mode in force instead of
// choosing one:
//
//   - the three modes look the same to someone who has never seen the other
//     two, so a guess would change the screen and say nothing;
//   - the answer has to name the command's own syntax, because that is what the
//     user needs next, and a bare "auto" would leave them to guess the rest.
func (m *uiModel) setTheme(arg string) tea.Cmd {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		m.statusText = fmt.Sprintf(i18n.T("theme: %s — /theme auto · dark · light"), string(theme.ActiveMode()))
		return nil
	}
	mode, ok := theme.Parse(arg)
	if !ok {
		m.statusText = fmt.Sprintf(i18n.T("%q is not a theme — /theme auto · dark · light"), arg)
		return nil
	}
	saveErr := theme.SetMode(mode)
	// The styles rebuild inside SetMode, through the hook — but every row already
	// rendered is cached as a finished string, so the transcript has to be asked
	// for again or the conversation keeps the previous palette until it scrolls.
	m.historyDirty = true
	if saveErr != nil {
		// The switch already applies for this session; only the persistence
		// failed, so say so and carry on rather than treating it as fatal.
		m.statusText = i18n.T("could not save the theme choice")
	}
	m.history = append(m.history, line{kindSys, fmt.Sprintf(i18n.T("theme: %s"), string(mode))})
	m.followVP()
	return nil
}
