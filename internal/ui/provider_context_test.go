package ui

import "testing"

import "github.com/dedomorozoff/dmcode/internal/config"

// A probe that lands after the provider was switched away must not rewrite the
// window of the provider now serving. A fresh answer for the same endpoint and
// model does update the provider, the pool entry and the meter.
func TestAProviderContextProbeUpdatesOnlyItsOwnEndpoint(t *testing.T) {
	m := newTurnModel(t)
	m.prov = config.Provider{BaseURL: "http://127.0.0.1:8080/v1", Model: "qwen2.5-coder:7b"}
	m.pool = []config.Provider{m.prov}
	m.busy = true // do not rebuild a runner that the test does not need

	// A stale answer for another endpoint is ignored whole.
	m.handleProviderContext(providerContextMsg{
		prov:    config.Provider{BaseURL: "http://other/v1", Model: "qwen2.5-coder:7b"},
		context: 4096,
	})
	if m.prov.Context != 0 {
		t.Fatalf("a stale probe set the context to %d", m.prov.Context)
	}

	// The answer for the active endpoint replaces the name-table guess.
	m.handleProviderContext(providerContextMsg{
		prov:    config.Provider{BaseURL: "http://127.0.0.1:8080/v1", Model: "qwen2.5-coder:7b"},
		context: 8192,
	})
	if m.prov.Context != 8192 {
		t.Errorf("provider context = %d, want 8192", m.prov.Context)
	}
	if m.pool[0].Context != 8192 {
		t.Errorf("pool context = %d, want 8192", m.pool[0].Context)
	}
	if m.exactWindow != 8192 {
		t.Errorf("exactWindow = %d, want 8192", m.exactWindow)
	}
}
