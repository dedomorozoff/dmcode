//go:build !windows

package winterm

// Relaunch is a no-op away from Windows: a Unix terminal decodes UTF-8 because
// the program speaks it, and there is no second terminal to hand the session to.
func Relaunch([]string, bool) bool { return false }

// UTF8Console is a no-op away from Windows, where a code page is not a thing the
// program can get wrong.
func UTF8Console() func() { return func() {} }
