package mcp

import (
	"fmt"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"

	"github.com/dedomorozoff/dmcode/internal/audit"
	"github.com/dedomorozoff/dmcode/internal/budget"
	"github.com/dedomorozoff/dmcode/internal/hooks"
	"github.com/dedomorozoff/dmcode/internal/perm"
	"github.com/dedomorozoff/dmcode/internal/toolerr"
)

// Policy is the same decorator chain built-in tools go through, handed to
// Toolsets by main. MCP tools are resolved lazily per turn, so they cannot be
// wrapped in main alongside the flat tool slice: the wrapper has to sit on the
// toolset and decorate whatever the server returns when it is asked.
type Policy struct {
	Perm   *perm.Set
	Hooks  *hooks.Set
	Budget *budget.Guard
}

// Wrap applies the same decorators to one server's tools, in the same order
// main uses for built-in tools: budget innermost, then permissions, hooks, the
// error classifier, and audit/redaction outermost. Wrapping in that order
// makes a permission refusal or a hook block return before the MCP tool — and
// before the server — is ever called; the budget counts only calls that got
// past both; and every result or error that leaves the server is classified,
// redacted and recorded in the audit journal like any built-in call.
func Wrap(ts []tool.Tool, server string, p Policy) ([]tool.Tool, error) {
	var err error
	if p.Budget != nil {
		if ts, err = budget.WrapAll(ts, p.Budget); err != nil {
			return nil, err
		}
	}
	if p.Perm != nil {
		if ts, err = perm.WrapExternal(ts, p.Perm, server); err != nil {
			return nil, err
		}
	}
	if p.Hooks != nil {
		if ts, err = hooks.WrapAll(ts, p.Hooks); err != nil {
			return nil, err
		}
	}
	if ts, err = toolerr.WrapAll(ts); err != nil {
		return nil, err
	}
	if ts, err = audit.WrapAll(ts); err != nil {
		return nil, err
	}
	return ts, nil
}

// wrappedToolset decorates a toolset's Tools method rather than its Name, so
// the ADK sees one toolset per configured server as before.
type wrappedToolset struct {
	inner  tool.Toolset
	server string
	policy Policy
}

func (w *wrappedToolset) Name() string { return w.inner.Name() }

func (w *wrappedToolset) Tools(ctx agent.ReadonlyContext) ([]tool.Tool, error) {
	ts, err := w.inner.Tools(ctx)
	if err != nil {
		return nil, err
	}
	out, err := Wrap(ts, w.server, w.policy)
	if err != nil {
		return nil, fmt.Errorf("mcp: server %q: %w", w.server, err)
	}
	return out, nil
}
