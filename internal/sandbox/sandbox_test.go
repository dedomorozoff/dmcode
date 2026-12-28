package sandbox

import (
	"os/exec"
	"strings"
	"testing"
)

func TestParseProfiles(t *testing.T) {
	cases := map[string]Profile{
		"":           Off,
		"off":        Off,
		" workspace": Workspace,
		"READ-ONLY":  ReadOnly,
	}
	for in, want := range cases {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Parse("whatever"); err == nil {
		t.Error("an unknown profile must be refused, not silently ignored")
	}
}

func lookupNone(string) (string, error) { return "", exec.ErrNotFound }
func lookupAt(name string) (string, error) {
	if name == "bwrap" || name == "sandbox-exec" {
		return "/usr/bin/" + name, nil
	}
	return "", exec.ErrNotFound
}

func TestOffLeavesTheCommandAlone(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "echo hi"}
	got, st := wrapFor("linux", lookupAt, argv, Spec{Profile: Off, Root: "/w"})
	if strings.Join(got, " ") != strings.Join(argv, " ") {
		t.Fatalf("off changed argv: %v", got)
	}
	if !st.Enforced || st.Note() != "" || st.Badge() != "" {
		t.Errorf("off status = %+v, want enforced no-op", st)
	}
}

func TestLinuxWorkspaceWrapsInBubblewrap(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "touch outside"}
	got, st := wrapFor("linux", lookupAt, argv, Spec{Profile: Workspace, Root: "/work/repo"})
	if !st.Enforced || st.Backend != "bubblewrap" {
		t.Fatalf("status = %+v, want enforced bubblewrap", st)
	}
	joined := strings.Join(got, " ")
	for _, want := range []string{
		"/usr/bin/bwrap", "--ro-bind / /", "--bind /work/repo /work/repo",
		"--unshare-net", "--chdir /work/repo", "-- /bin/sh -c touch outside",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("argv %q missing %q", joined, want)
		}
	}
	if strings.Contains(joined, "--bind / /") {
		t.Errorf("the root filesystem was made writable: %q", joined)
	}
}

func TestLinuxReadOnlyAllowsNoWorkspaceWrite(t *testing.T) {
	got, st := wrapFor("linux", lookupAt, []string{"sh"}, Spec{Profile: ReadOnly, Root: "/work/repo"})
	if !st.Enforced {
		t.Fatalf("status = %+v, want enforced", st)
	}
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "--bind /work/repo") {
		t.Errorf("read-only profile bound the workspace writable: %q", joined)
	}
	if !strings.Contains(joined, "--ro-bind / /") {
		t.Errorf("read-only profile did not make the filesystem read-only: %q", joined)
	}
}

func TestLinuxNetworkCanBeAllowed(t *testing.T) {
	got, _ := wrapFor("linux", lookupAt, []string{"sh"}, Spec{Profile: Workspace, Root: "/w", AllowNetwork: true})
	if strings.Contains(strings.Join(got, " "), "--unshare-net") {
		t.Errorf("network was denied although allowed: %v", got)
	}
}

func TestDarwinWorkspaceWrapsInSandboxExec(t *testing.T) {
	got, st := wrapFor("darwin", lookupAt, []string{"sh"}, Spec{Profile: Workspace, Root: "/Users/me/repo"})
	if !st.Enforced || st.Backend != "sandbox-exec" {
		t.Fatalf("status = %+v, want enforced sandbox-exec", st)
	}
	if got[0] != "/usr/bin/sandbox-exec" || got[1] != "-p" {
		t.Fatalf("argv head = %v, want sandbox-exec -p", got[:2])
	}
	profile := got[2]
	for _, want := range []string{"(deny file-write*)", "/Users/me/repo", "(deny network*)"} {
		if !strings.Contains(profile, want) {
			t.Errorf("profile %q missing %q", profile, want)
		}
	}
	if strings.Join(got[3:], " ") != "-- sh" {
		t.Errorf("wrapped command = %v", got[3:])
	}
}

func TestDarwinReadOnlyDeniesTheWorkspaceWrite(t *testing.T) {
	got, _ := wrapFor("darwin", lookupAt, []string{"sh"}, Spec{Profile: ReadOnly, Root: "/Users/me/repo"})
	if strings.Contains(got[2], "/Users/me/repo") {
		t.Errorf("read-only profile allowed writing the workspace: %q", got[2])
	}
}

func TestNoBackendIsReportedNotPretended(t *testing.T) {
	argv := []string{"cmd", "/c", "echo hi"}
	got, st := wrapFor("windows", lookupAt, argv, Spec{Profile: Workspace, Root: `C:\repo`})
	if strings.Join(got, " ") != strings.Join(argv, " ") {
		t.Fatalf("without a backend argv changed: %v", got)
	}
	if st.Enforced {
		t.Fatalf("status claims enforcement with no backend: %+v", st)
	}
	if !strings.Contains(st.Note(), "NOT enforced") || !strings.Contains(st.Note(), "unsandboxed") {
		t.Errorf("note = %q, want an explicit unsandboxed warning", st.Note())
	}
	if st.Badge() != "UNSANDBOXED" {
		t.Errorf("badge = %q, want UNSANDBOXED", st.Badge())
	}
}

func TestMissingToolIsReported(t *testing.T) {
	_, st := wrapFor("linux", lookupNone, []string{"sh"}, Spec{Profile: Workspace, Root: "/w"})
	if st.Enforced || !strings.Contains(st.Reason, "bwrap") {
		t.Errorf("status = %+v, want enforced=false why=bwrap", st)
	}
}

func TestActiveStatusReadsTheConfiguredProfile(t *testing.T) {
	Configure(Off, false)
	t.Cleanup(func() { Configure(Off, false) })
	if ActiveStatus().Badge() != "" {
		t.Errorf("off profile must not show a badge: %+v", ActiveStatus())
	}
	Configure(Workspace, false)
	st := ActiveStatus()
	if st.Requested != Workspace || st.Badge() == "" {
		t.Errorf("status = %+v, want the workspace profile represented", st)
	}
}
