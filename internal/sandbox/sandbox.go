// Package sandbox turns a policy profile into a mechanical restriction around
// a shell command.
//
// The permission rules are declarative: they say "this command is not
// allowed". A sandbox is different in kind — it is the operating system's own
// restriction, so a command that slips past a text rule still cannot write
// outside the workspace (or at all, in read-only mode). The two are meant to
// be worn together, never one instead of the other.
//
// Three profiles exist:
//
//   - off — the default and the historical behaviour: the shell reaches
//     anything the user can.
//   - workspace — the command may write inside the workspace; the rest of the
//     filesystem stays read-only, and the network is denied unless the user
//     allows it.
//   - read-only — the command may not write the filesystem, and the network is
//     denied unless allowed.
//
// A profile is only as good as the backend the machine offers. On Linux that
// is bubblewrap (`bwrap`), on macOS `sandbox-exec`; on Windows there is no
// user-mode filesystem sandbox dmcode can install without an AppContainer and a
// restricted token, so an active profile is reported as UNSANDBOXED rather than
// pretended. The package is deliberately honest about that: Wrap always returns
// a Status saying whether the restriction was actually applied, and the command
// result carries the note when it was not.
package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Profile is how much of the machine a shell command may touch.
type Profile string

const (
	Off       Profile = "off"
	Workspace Profile = "workspace"
	ReadOnly  Profile = "read-only"
)

// Parse validates a profile name. Empty means Off, the default.
func Parse(s string) (Profile, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "off", "none":
		return Off, nil
	case "workspace", "workspace-write", "write":
		return Workspace, nil
	case "read-only", "readonly", "ro":
		return ReadOnly, nil
	}
	return "", fmt.Errorf("unknown sandbox profile %q (use off, workspace or read-only)", s)
}

// Active reports whether the profile asks for a sandbox at all.
func (p Profile) Active() bool { return p != Off && p != "" }

// Status says what actually happened when a profile was applied.
type Status struct {
	// Requested is the profile the user asked for.
	Requested Profile
	// Enforced is true only when a backend wrapped the command.
	Enforced bool
	// Backend names the mechanism, or "none".
	Backend string
	// Reason explains why an active profile could not be enforced.
	Reason string
}

// Note is the line appended to a command's output when an active profile was
// requested but could not be enforced. It is empty when the command ran
// sandboxed or the profile is off.
func (s Status) Note() string {
	if !s.Requested.Active() || s.Enforced {
		return ""
	}
	return fmt.Sprintf("[sandbox: %s requested but NOT enforced — %s; the command ran unsandboxed]", s.Requested, s.Reason)
}

// Badge is what the status bar shows: empty for off, the profile when it is
// enforced, UNSANDBOXED when it is not.
func (s Status) Badge() string {
	if !s.Requested.Active() {
		return ""
	}
	if s.Enforced {
		return strings.ToUpper(string(s.Requested))
	}
	return "UNSANDBOXED"
}

// Spec is the input to Wrap: the profile and what it protects.
type Spec struct {
	Profile      Profile
	Root         string
	AllowNetwork bool
}

// configured is the process-wide profile, set by main from the flag, the
// environment or settings.json. A package variable for the same reason the
// permission decorator's configuration is one: the shell is run from a tool
// function that has no channel for it, and one active profile is the truth.
var (
	mu         sync.RWMutex
	configured = Spec{Profile: Off}
)

// Configure sets the active profile for this process. Root is filled in by the
// tools at wrap time because /cd moves it.
func Configure(p Profile, allowNetwork bool) {
	mu.Lock()
	defer mu.Unlock()
	configured = Spec{Profile: p, AllowNetwork: allowNetwork}
}

// Active returns the configured profile.
func Active() Profile {
	mu.RLock()
	defer mu.RUnlock()
	return configured.Profile
}

// AllowNetwork reports whether the configured profile lets commands use the
// network.
func AllowNetwork() bool {
	mu.RLock()
	defer mu.RUnlock()
	return configured.AllowNetwork
}

// ActiveStatus is the status of the configured profile on this machine, with
// the workspace root not yet known. The status bar uses it for its badge.
func ActiveStatus() Status {
	mu.RLock()
	p, net := configured.Profile, configured.AllowNetwork
	mu.RUnlock()
	return Probe(p, net)
}

// Probe reports whether a profile can be enforced on this machine, without
// wrapping a command. It is what the status bar asks.
func Probe(p Profile, allowNetwork bool) Status {
	if !p.Active() {
		return Status{Requested: Off, Enforced: true, Backend: "none"}
	}
	_, backend, reason := backendFor(runtime.GOOS, exec.LookPath)
	if reason != "" {
		return Status{Requested: p, Backend: "none", Reason: reason}
	}
	return Status{Requested: p, Enforced: true, Backend: backend}
}

// backendFor names the wrapping mechanism for a platform. lookPath is a seam
// so the decision can be tested for another OS on this one.
func backendFor(goos string, look func(string) (string, error)) (path, name, reason string) {
	switch goos {
	case "linux":
		p, err := look("bwrap")
		if err != nil {
			return "", "", "bubblewrap (bwrap) not found in PATH"
		}
		return p, "bubblewrap", ""
	case "darwin":
		p, err := look("sandbox-exec")
		if err != nil {
			return "", "", "sandbox-exec not found in PATH"
		}
		return p, "sandbox-exec", ""
	default:
		return "", "", "no filesystem sandbox backend is available on " + goos
	}
}

// Wrap returns the argv to execute for spec and the status of the restriction.
// When the profile is off, or no backend exists, argv is returned unchanged and
// Status says exactly that.
func Wrap(argv []string, spec Spec) ([]string, Status) {
	return wrapFor(runtime.GOOS, exec.LookPath, argv, spec)
}

func wrapFor(goos string, look func(string) (string, error), argv []string, spec Spec) ([]string, Status) {
	if !spec.Profile.Active() {
		return argv, Status{Requested: Off, Enforced: true, Backend: "none"}
	}
	path, backend, reason := backendFor(goos, look)
	if reason != "" {
		return argv, Status{Requested: spec.Profile, Backend: "none", Reason: reason}
	}
	if len(argv) == 0 {
		return argv, Status{Requested: spec.Profile, Backend: backend, Reason: "no command to wrap"}
	}
	out := wrapPlatform(goos, path, argv, spec)
	if out == nil {
		return argv, Status{Requested: spec.Profile, Backend: backend, Reason: "the profile could not be expressed for " + goos}
	}
	return out, Status{Requested: spec.Profile, Enforced: true, Backend: backend}
}

// wrapPlatform builds the platform's wrapped argv, or nil when the profile
// cannot be expressed there.
func wrapPlatform(goos, backendPath string, argv []string, spec Spec) []string {
	switch goos {
	case "linux":
		return bubblewrapArgv(backendPath, argv, spec)
	case "darwin":
		return sandboxExecArgv(backendPath, argv, spec)
	}
	return nil
}

// bubblewrapArgv wraps a command in bubblewrap:
//
//	--ro-bind / /        the whole filesystem is read-only
//	--bind root root     only the workspace is writable (workspace profile)
//	--dev-bind /dev /dev and /proc for ordinary programs
//	--tmpfs /tmp         a private scratch directory
//	--unshare-net        unless the user allowed the network
//	--die-with-parent    a cancelled command takes its sandbox with it
func bubblewrapArgv(bwrap string, argv []string, spec Spec) []string {
	root := spec.Root
	out := []string{bwrap, "--die-with-parent", "--new-session", "--ro-bind", "/", "/"}
	if spec.Profile == Workspace && root != "" {
		out = append(out, "--bind", root, root)
	}
	out = append(out, "--dev-bind", "/dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp")
	if !spec.AllowNetwork {
		out = append(out, "--unshare-net")
	}
	if root != "" {
		out = append(out, "--chdir", root)
	}
	out = append(out, "--")
	return append(out, argv...)
}

// sandboxExecArgv wraps a command in macOS's sandbox-exec. The profile allows
// everything by default, then denies writes and re-allows only the workspace
// (for the workspace profile), the temporary directory and /dev/null. Network
// is denied with deny network* unless allowed.
func sandboxExecArgv(sandboxExec string, argv []string, spec Spec) []string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n(allow file-write*\n")
	if spec.Profile == Workspace && spec.Root != "" {
		fmt.Fprintf(&b, "  (subpath %q)\n", rootedPath(spec.Root))
	}
	b.WriteString("  (subpath \"/tmp\")\n  (subpath \"/private/tmp\")\n  (literal \"/dev/null\")\n)\n")
	if !spec.AllowNetwork {
		b.WriteString("(deny network*)\n")
	}
	return append([]string{sandboxExec, "-p", b.String(), "--"}, argv...)
}

// rootedPath cleans a path for a sandbox profile and makes it absolute where
// possible; sandbox-exec resolves subpaths literally, so a relative root would
// allow nothing.
func rootedPath(root string) string {
	if strings.HasPrefix(root, "/") || (len(root) >= 3 && root[1] == ':') {
		return root
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// FromEnv reads the profile and network setting from the environment. The
// explicit flag and settings file are applied by main before Configure.
func FromEnv() (Profile, bool) {
	p, _ := Parse(os.Getenv("DMCODE_SANDBOX"))
	net := false
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DMCODE_SANDBOX_NET"))) {
	case "1", "true", "yes", "on":
		net = true
	}
	return p, net
}
