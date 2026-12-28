package agent

import (
	"strings"
	"testing"
)

func TestEveryWorkingModeUsesVerifyAndReportsIt(t *testing.T) {
	for _, mode := range []struct {
		name string
		m    Mode
	}{
		{"act", ModeAct}, {"yolo", ModeYolo},
	} {
		inst := instructionFor(mode.m)
		if !strings.Contains(inst, "verify") {
			t.Errorf("%s mode never names the verify tool", mode.name)
		}
		if !strings.Contains(inst, "not a finished change") {
			t.Errorf("%s mode does not say an unverified change is unfinished", mode.name)
		}
	}
	if !strings.Contains(instructionFor(ModePlan), "verify") {
		t.Error("plan mode never asks what would be verified afterwards")
	}
}
