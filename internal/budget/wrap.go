package budget

import (
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
)

// runnable is what the framework actually calls: a tool's declaration and its
// body live on this wider interface, which the ADK asserts for at call time.
type runnable interface {
	tool.Tool
	Declaration() *genai.FunctionDeclaration
	Run(ctx agent.Context, args any) (map[string]any, error)
}

// WrapAll puts the guard around a tool set.
//
// It is a decorator for the same reason the permission one is: the count has to
// see every call, and a place that counts some calls is a budget that silently
// undercounts — the agent then reads twice as far before anything is said.
func WrapAll(ts []tool.Tool, g *Guard) ([]tool.Tool, error) {
	if g == nil {
		return ts, nil
	}
	out := make([]tool.Tool, 0, len(ts))
	for _, t := range ts {
		if _, ok := t.(*counted); ok {
			out = append(out, t)
			continue
		}
		r, ok := t.(runnable)
		if !ok {
			// A tool with no declaration or no Run cannot be called at all, so
			// there is nothing to count; it stays as it is rather than failing a
			// startup over a tool the framework would refuse anyway.
			out = append(out, t)
			continue
		}
		out = append(out, &counted{runnable: r, guard: g})
	}
	return out, nil
}

// counted is the decorator.
type counted struct {
	runnable
	guard *Guard
}

// ProcessRequest packs itself, for the reason both other decorators document:
// the framework requires this method on every tool and then calls Run on
// whatever the tool filed into the request — a function tool files itself.
// Delegating would put the uncounted tool on the wire, and the budget would
// exist without ever counting anything.
func (c *counted) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, c)
}

func (c *counted) Run(ctx agent.Context, args any) (map[string]any, error) {
	out, err := c.runnable.Run(ctx, args)
	// A call that failed is not a read that succeeded: it neither advances the
	// streak nor is worth a note, and the error is the answer the model needs.
	if err != nil {
		return out, err
	}
	note := c.guard.Note(c.Name())
	if note == "" {
		return out, err
	}
	if out == nil {
		out = map[string]any{}
	}
	// The note rides in the result rather than replacing it: the model needs the
	// read *and* the advice, and the UI's result renderer shows unknown fields,
	// so the user sees why the agent was told to stop.
	out["note"] = note
	return out, err
}
