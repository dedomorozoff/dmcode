package host_test

import (
	"testing"

	"github.com/dedomorozoff/dmcode/internal/host"
)

// TestCompactionNeedsARealWindow is the rule the TUI has always followed and
// the headless runner must not weaken: a threshold invented from a guess would
// rewrite a conversation that was never near full.
func TestCompactionNeedsARealWindow(t *testing.T) {
	for _, window := range []int{0, -1, 1_000, 1_428} {
		if got := host.CompactionConfig(window); got != nil {
			t.Errorf("window %d produced a threshold of %d, want none", window, got.TokenThreshold)
		}
	}
}

func TestCompactionKeepsTheTailRaw(t *testing.T) {
	got := host.CompactionConfig(100_000)
	if got == nil {
		t.Fatal("a known window produced no compaction config")
	}
	if got.TokenThreshold != 70_000 {
		t.Errorf("threshold = %d, want 70000 (70%% of the window)", got.TokenThreshold)
	}
	if got.EventRetentionSize != 8 {
		t.Errorf("tail = %d, want 8 events", got.EventRetentionSize)
	}
}

// TestRunnerConfigIsShared is the guard against the bug this function exists
// for: a runner built without the compaction settings silently stops
// summarizing, and nothing on screen says so.
func TestRunnerConfigIsShared(t *testing.T) {
	cfg := host.RunnerConfig(nil, nil, 100_000)
	if cfg.AppName != host.AppName {
		t.Errorf("AppName = %q, want %q", cfg.AppName, host.AppName)
	}
	if !cfg.AutoCreateSession {
		t.Error("AutoCreateSession is off: a first turn would fail to find its session")
	}
	if cfg.Compaction == nil || cfg.Compaction.TokenThreshold != 70_000 {
		t.Errorf("compaction was not carried: %+v", cfg.Compaction)
	}
	if host.RunnerConfig(nil, nil, 0).Compaction != nil {
		t.Error("an unknown window still produced a compaction threshold")
	}
}
