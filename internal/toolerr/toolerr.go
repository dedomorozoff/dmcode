// Package toolerr turns a tool's Go error into a result the model can act on.
//
// A tool that returns an error reaches the model as {"error": "..."} and
// nothing else: no hint whether the arguments were wrong, whether the failure
// is worth another attempt, or whether the user's own policy refused it. The
// model then often repeats the same call, which is the loop these four
// categories exist to break:
//
//   - fix_arguments: the call was wrong and the same call will fail again.
//   - retry: the failure may be transient; try at most once more.
//   - do_not_retry: another call cannot help; report the problem instead.
//   - permission: the policy or the operating system refused it.
//
// The decorator sits inside the audit/redaction layer so the classified map
// goes through redaction like every other result, and it keeps the error text
// in "error" so the transcript still shows what failed.
package toolerr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
)

// The four categories a tool error can carry.
const (
	FixArguments = "fix_arguments"
	Retry        = "retry"
	DoNotRetry   = "do_not_retry"
	Permission   = "permission"
)

// runnable is the wider interface the framework actually calls, the same shape
// the permission, hook, budget and audit decorators use.
type runnable interface {
	tool.Tool
	Declaration() *genai.FunctionDeclaration
	Run(ctx agent.Context, args any) (map[string]any, error)
}

// WrapAll puts the error classifier around a tool set. It is idempotent, like
// the other decorators, so wrapping a set twice puts one classifier around it.
func WrapAll(ts []tool.Tool) ([]tool.Tool, error) {
	out := make([]tool.Tool, 0, len(ts))
	for _, t := range ts {
		if _, ok := t.(*classified); ok {
			out = append(out, t)
			continue
		}
		r, ok := t.(runnable)
		if !ok {
			return nil, fmt.Errorf("toolerr: tool %q cannot be wrapped: it has no Declaration or Run", t.Name())
		}
		out = append(out, &classified{runnable: r})
	}
	return out, nil
}

type classified struct {
	runnable
}

// ProcessRequest packs the wrapper itself: delegating to the inner tool would
// put the unwrapped one on the wire and the classifier would never run.
func (c *classified) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, c)
}

func (c *classified) Run(ctx agent.Context, args any) (map[string]any, error) {
	result, err := c.runnable.Run(ctx, args)
	if err == nil {
		return result, nil
	}
	// The classified map is a normal result: the turn carries on, the model
	// reads the category and what_to_do, and the transcript draws the reason.
	return Explain(err), nil
}

// Explain turns an error into the result map the model receives. It is
// exported so a test can assert the categories without a session.
func Explain(err error) map[string]any {
	if err == nil {
		return nil
	}
	cat, what := Classify(err)
	m := map[string]any{
		"error":          err.Error(),
		"error_category": cat,
		"what_to_do":     what,
	}
	if cat == DoNotRetry || cat == Permission {
		m["do_not_retry"] = true
	}
	return m
}

// Classify names the category and the instruction that goes with it. The order
// of the rules is the point: a refusal or a cancellation is not an argument
// problem even when its text also says "not found".
func Classify(err error) (category, whatToDo string) {
	if err == nil {
		return "", ""
	}
	msg := strings.ToLower(err.Error())

	switch {
	case errors.Is(err, context.Canceled):
		return DoNotRetry, "The turn was cancelled by the user. Do not call tools for this turn; wait for the next instruction."
	case errors.Is(err, context.DeadlineExceeded):
		return DoNotRetry, "The time limit ran out. Do not repeat the same call; report what is still unfinished and why."
	case isPermission(err, msg):
		return Permission, "This call is refused by the policy or the operating system. Do not repeat it or work around it; say what you needed and why, and let the user decide."
	case isDoNotRetry(msg):
		return DoNotRetry, "Repeating this call will not help. Use the alternative the error names, or report the problem and stop."
	case isTransient(msg):
		return Retry, "This may be transient. Try at most once more; if it fails the same way, stop and report the error instead of calling it again."
	case isArgumentError(err, msg):
		return FixArguments, "The call will fail again unchanged. Fix the arguments first: check the error above, re-read the file or list the directory when the message says so, then retry with corrected arguments."
	default:
		return Retry, "The call failed. You may retry once with the same arguments; if it fails again, stop and report the error instead of repeating the call."
	}
}

func isPermission(err error, msg string) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	// tools.ErrOutsideRoot's text is stable and checked here rather than by
	// importing the tools package: the classifier must stay a leaf.
	for _, s := range []string{
		"permission denied",
		"outside the working directory",
		"not allowed to",
		"refused by",
		"blocked by",
		"will not run this",
		"is refused by the rule",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func isDoNotRetry(msg string) bool {
	for _, s := range []string{
		"no language server",
		"install it",
		"binary patches are not supported",
		"rename and copy patches are not supported",
		"not supported",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func isTransient(msg string) bool {
	for _, s := range []string{
		"timed out",
		"timeout",
		"try again",
		"try once more",
		"still be indexing",
		"connection reset",
		"connection refused",
		"broken pipe",
		"unexpected eof",
		"no such host",
		"i/o timeout",
		"rate limit",
		"temporarily unavailable",
		"request failed:",
		"search request failed",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func isArgumentError(err error, msg string) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	for _, s := range []string{
		"not found",
		"does not exist",
		"no such file",
		"is not a directory",
		"is required",
		"is a folder",
		"already exists",
		"invalid",
		"cannot parse",
		"cannot unmarshal",
		"jsonschema",
		"unknown field",
		"unknown property",
		"old_string",
		"changed since it was read",
		"read the file again",
		"matches multiple",
		"line counts from 1",
		"past the end",
		"at most 20 files",
		"no file changes",
		"the patch names no file",
		"the url is empty",
		"does not parse",
		"only http(s) urls",
		"the query is empty",
		"invalid regex",
		"invalid glob",
		"no usable index",
		"call rag_index",
		"no command with the handle",
		"which command?",
		"no command to run",
		"no content was saved",
		"the saved content is missing",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}
