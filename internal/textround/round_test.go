package textround

import "testing"

// TestPartialsPassThrough is the plain streaming case: a delta is new text and
// goes out unchanged.
func TestPartialsPassThrough(t *testing.T) {
	var r Round
	if d, rep := r.Add("## Done\n", true); d != "## Done\n" || rep {
		t.Fatalf("a partial must be passed through as a delta, got %q replace=%v", d, rep)
	}
}

// TestTheClosingCopyAddsNothing is the common shape: the finalised response is
// exactly what the deltas already delivered.
func TestTheClosingCopyAddsNothing(t *testing.T) {
	var r Round
	r.Add("## Done\n", true)
	if d, rep := r.Add("## Done\n", false); d != "" || rep {
		t.Fatalf("the closing response repeated the deltas: %q replace=%v", d, rep)
	}
}

// TestOnlyTheMissingSuffixIsSent covers the provider whose closing response
// carries a little more than its deltas did.
func TestOnlyTheMissingSuffixIsSent(t *testing.T) {
	var r Round
	r.Add("## Done\n\nтаблица", true)
	if d, rep := r.Add("## Done\n\nтаблица \n", false); d != " \n" || rep {
		t.Fatalf("only the missing suffix may be sent, got %q replace=%v", d, rep)
	}
}

// TestARewrittenRoundIsReplaced is the case a suffix cannot cover: the closing
// text is not an extension of the deltas at all.
func TestARewrittenRoundIsReplaced(t *testing.T) {
	var r Round
	r.Add("черновик\n", true)
	if d, rep := r.Add("исправлено\n", false); !rep || d != "исправлено\n" {
		t.Fatalf("a rewrite must replace the round, got %q replace=%v", d, rep)
	}
}

// TestAnEmptyClosingResponseStillEndsTheRound is the tool-call round: it
// carries no text, and the next round must not be compared against this one.
func TestAnEmptyClosingResponseStillEndsTheRound(t *testing.T) {
	var r Round
	r.Add("Смотрю.\n", true)
	if d, rep := r.Add("", false); d != "" || rep {
		t.Fatalf("an empty closing response said %q replace=%v", d, rep)
	}
	if d, _ := r.Add("Дальше.\n", true); d != "Дальше.\n" {
		t.Fatalf("the next round inherited the previous one: %q", d)
	}
	if d, _ := r.Add("Дальше.\n", false); d != "" {
		t.Fatalf("the next round's closing copy was treated as new: %q", d)
	}
}
