package audit

import (
	"fmt"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"

	"github.com/dedomorozoff/dmcode/internal/redact"
)

// runnable is the wider interface the framework actually calls, the same shape
// the permission and hook decorators use.
type runnable interface {
	tool.Tool
	Declaration() *genai.FunctionDeclaration
	Run(ctx agent.Context, args any) (map[string]any, error)
}

// WrapAll puts the audit and redaction layer around a tool set.
//
// It sits outermost so it sees the decision the inner layers reached — a policy
// denial or a hook block is still a result map, and that map is what gets
// recorded as "deny". On the way back it redacts every string in the result,
// which is the one place every tool's output passes through: the model, the
// transcript, the session store, an export and a JSON stream all see the
// redacted copy rather than the secret.
func WrapAll(ts []tool.Tool) ([]tool.Tool, error) {
	out := make([]tool.Tool, 0, len(ts))
	for _, t := range ts {
		if _, ok := t.(*audited); ok {
			out = append(out, t)
			continue
		}
		r, ok := t.(runnable)
		if !ok {
			return nil, fmt.Errorf("audit: tool %q cannot be wrapped: it has no Declaration or Run", t.Name())
		}
		out = append(out, &audited{runnable: r})
	}
	return out, nil
}

type audited struct {
	runnable
}

// ProcessRequest packs the wrapper itself: delegating to the inner tool would
// put the unwrapped one on the wire and the audit/redaction layer would never
// run in a real session.
func (a *audited) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, a)
}

func (a *audited) Run(ctx agent.Context, args any) (map[string]any, error) {
	start := time.Now()
	session := Session()
	maskedArgs, _ := redact.Value(asMap(args)).(map[string]any)

	result, err := a.runnable.Run(ctx, args)
	clean, _ := redact.Value(asMap(result)).(map[string]any)
	if clean == nil {
		clean = map[string]any{}
	}
	if err != nil && result == nil {
		// A failed tool with no result map still returns a map to the caller,
		// and the error text is redacted on the way into the audit log.
		clean = map[string]any{}
	}

	rec := Record{
		Tool:       a.Name(),
		Args:       maskedArgs,
		DurationMS: time.Since(start).Milliseconds(),
		Decision:   classify(clean, err),
	}
	if err != nil {
		rec.Reason = redact.Text(err.Error())
	} else if r := denialReason(clean); r != "" {
		rec.Reason = r
	} else if e, ok := clean["error"]; ok && e != nil {
		rec.Reason = redact.Text(fmt.Sprint(e))
	}
	if code, ok := exitCode(clean); ok {
		rec.ExitCode = &code
	}
	_ = Append(session, rec)

	if err != nil {
		return clean, err
	}
	return clean, nil
}

// classify names what happened: a policy refusal or a hook block is a denial,
// a tool error is an error, anything else ran.
func classify(result map[string]any, err error) string {
	if err != nil {
		return "error"
	}
	// The tool-error classifier turns a Go error into a result map with an
	// "error" key, so a classified failure is still an error in the audit log.
	if _, ok := result["error"]; ok {
		return "error"
	}
	if _, ok := result["denied"]; ok {
		return "deny"
	}
	if blocked, _ := result["blocked_by_hook"].(bool); blocked {
		return "deny"
	}
	return "allow"
}

// denialReason pulls the human-readable reason out of the refusal shapes the
// permission and hook decorators produce.
func denialReason(result map[string]any) string {
	if v, ok := result["denied"]; ok {
		if s, ok := v.(string); ok {
			return redact.Text(s)
		}
		return redact.Text(fmt.Sprint(v))
	}
	if blocked, _ := result["blocked_by_hook"].(bool); blocked {
		if s, ok := result["reason"].(string); ok {
			return redact.Text(s)
		}
		return "blocked by hook"
	}
	return ""
}

// exitCode reads a numeric exit_code from a tool result, whatever concrete
// number type the decoder chose.
func exitCode(result map[string]any) (int, bool) {
	v, ok := result["exit_code"]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case int32:
		return int(n), true
	case float64:
		return int(n), true
	case float32:
		return int(n), true
	case jsonNumber:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
	}
	return 0, false
}

// jsonNumber is the subset of encoding/json.Number used here, declared locally
// so the switch does not need an import for one case.
type jsonNumber interface {
	Int64() (int64, error)
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}
