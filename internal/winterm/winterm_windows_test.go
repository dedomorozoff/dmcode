package winterm

// The launcher's creation attributes are Windows-only, and one field of them is
// the bug this file exists to keep out.

import "testing"

// TestTheLauncherIsNotStartedHidden guards the failure that made a double-click
// do nothing at all: STARTF_USESHOWWINDOW with SW_HIDE applies to the first
// ShowWindow of the process that is started, and the first launch of a session
// starts Windows Terminal itself. The window was born hidden and, because the
// terminal is single-instance, every later launch forwarded a tab into it — the
// old console closed as designed and no window ever appeared.
//
// A test cannot click a double-click, but it can hold the one bit that decides
// it.
func TestTheLauncherIsNotStartedHidden(t *testing.T) {
	attr := launchAttr()
	if attr.HideWindow {
		t.Fatal("HideWindow is set: Windows Terminal's first window would be created hidden")
	}
	if attr.CreationFlags == 0 {
		t.Fatal("the launcher must be detached from this console: CreationFlags is 0")
	}
}
