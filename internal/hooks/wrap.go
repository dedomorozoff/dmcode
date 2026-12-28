package hooks

import (
	"fmt"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
)

// runnable is the wider interface the framework calls: `tool.Tool` is only the
// name and the description.
type runnable interface {
	tool.Tool
	Declaration() *genai.FunctionDeclaration
	Run(ctx agent.Context, args any) (map[string]any, error)
}

// WrapAll puts the hooks around a tool set.
//
// It is the same shape as the permission decorator, and that is the point:
// permissions are applied first, then this, so a hook never sees a call the
// rules already refused. Neither decorator knows about the other, and each is
// tested on its own; the composition is one line in main and one test.
func WrapAll(ts []tool.Tool, s *Set) ([]tool.Tool, error) {
	if s == nil || s.Len() == 0 {
		return ts, nil
	}
	out := make([]tool.Tool, 0, len(ts))
	for _, t := range ts {
		if _, ok := t.(*hooked); ok {
			out = append(out, t)
			continue
		}
		r, ok := t.(runnable)
		if !ok {
			return nil, fmt.Errorf("hooks: tool %q cannot be wrapped: it has no Declaration or Run", t.Name())
		}
		out = append(out, &hooked{runnable: r, set: s})
	}
	return out, nil
}

type hooked struct {
	runnable
	set *Set
}

// ProcessRequest is the same trap the permission decorator fell into, and it is
// handled the same way: the framework calls Run on whatever the tool files in
// the request, and a function tool files itself. Handing that call to the inner
// tool would put the unwrapped one on the wire, and the hooks would exist
// without ever running.
func (h *hooked) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, h)
}

// WrapSubagentStop puts the SubagentStop event around the delegation tool.
// It is separate from WrapAll because the event belongs to one tool's after-
// the-fact report, not to every pre/post call, and main knows which tool that
// is while the hooks package does not.
func WrapSubagentStop(t tool.Tool, s *Set) (tool.Tool, error) {
	if s == nil || len(s.subStop) == 0 {
		return t, nil
	}
	r, ok := t.(runnable)
	if !ok {
		return nil, fmt.Errorf("hooks: tool %q cannot be wrapped: it has no Declaration or Run", t.Name())
	}
	return &subagentHooked{runnable: r, set: s}, nil
}

type subagentHooked struct {
	runnable
	set *Set
}

func (h *subagentHooked) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, h)
}

func (h *subagentHooked) Run(ctx agent.Context, args any) (map[string]any, error) {
	result, err := h.runnable.Run(ctx, args)
	input := asMap(args)
	agentName := anyString(input["agent"])
	if agentName == "" {
		agentName = "default"
	}
	report := anyString(asMap(result)["report"])
	out := h.set.SubagentStop(ctx, agentName, report)
	if result == nil {
		result = map[string]any{}
	}
	var carried []string
	carried = append(carried, out.Notes...)
	if out.Context != "" {
		result["hook_context"] = join(anyString(result["hook_context"]), out.Context)
	}
	if len(carried) > 0 {
		existing := stringList(result["hook_notes"])
		result["hook_notes"] = append(existing, carried...)
	}
	return result, err
}

func stringList(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (h *hooked) Run(ctx agent.Context, args any) (map[string]any, error) {
	input := asMap(args)

	pre := h.set.Pre(ctx, h.Name(), input)
	var carried []string
	carried = append(carried, pre.Notes...)
	if pre.Deny {
		// A hook that refuses is text, not an error, for the reason the
		// permission rules are: a tool error invites the retry the user's own
		// script just refused.
		return map[string]any{
			"blocked_by_hook": true,
			"reason":          pre.Reason,
			"do_not_retry":    true,
			"what_to_do":      "A hook in the user's own configuration refused this call. Do not call it again with the same arguments. Say what you wanted to do and why it is needed.",
		}, nil
	}

	result, err := h.runnable.Run(ctx, args)

	post := h.set.Post(ctx, h.Name(), input, asMap(result))
	carried = append(carried, post.Notes...)
	if result == nil {
		result = map[string]any{}
	}
	if err != nil {
		// The tool failed on its own. The post hooks still ran — a formatter
		// has nothing to do after a failure, but a hook that logs does.
		if len(carried) > 0 {
			result["hook_notes"] = carried
		}
		return result, err
	}
	if pre.Context != "" {
		result["hook_context"] = pre.Context
	}
	if post.Context != "" {
		result["hook_context"] = join(anyString(result["hook_context"]), post.Context)
	}
	if len(carried) > 0 {
		result["hook_notes"] = carried
	}
	return result, nil
}

// asMap is the shape a tool sees and returns: a JSON object. Anything else is
// passed through as an empty object rather than passed along, because the
// payload is JSON and a non-object would fail to encode on stdin.
func asMap(v any) map[string]any {
	switch x := v.(type) {
	case nil:
		return map[string]any{}
	case map[string]any:
		return x
	default:
		return map[string]any{}
	}
}

func anyString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
