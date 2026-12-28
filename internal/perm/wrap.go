package perm

import (
	"context"
	"fmt"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
)

// runnable is what the framework actually calls. `tool.Tool` is only the name,
// the description and the long-running flag; the declaration and the call live
// on this wider interface, which the ADK asserts for at call time.
type runnable interface {
	tool.Tool
	Declaration() *genai.FunctionDeclaration
	Run(ctx agent.Context, args any) (map[string]any, error)
}

// WrapAll guards a whole tool set. It is the only entry point on purpose: a
// caller that wrapped some tools and not others would be a policy with a gap,
// and nothing downstream could tell.
func WrapAll(ts []tool.Tool, s *Set) ([]tool.Tool, error) {
	return wrapWith(ts, s, Classify)
}

// WrapExternal guards tools whose names come from outside dmcode — MCP servers.
// They are classified by server/tool rather than by the built-in table, so an
// unknown MCP tool is governed by the user's rules instead of either running
// free or stopping startup.
func WrapExternal(ts []tool.Tool, s *Set, server string) ([]tool.Tool, error) {
	return wrapWith(ts, s, func(name string) (Class, bool) {
		return ClassifyMCP(server, name), true
	})
}

func wrapWith(ts []tool.Tool, s *Set, classify func(string) (Class, bool)) ([]tool.Tool, error) {
	if s == nil {
		return ts, nil
	}
	// A set with no rules still wraps. It used to return the tools untouched, and
	// that made the posture unreachable: auto-edit says "ask about the shell"
	// without a rules file, and a set with no file is the normal case — so the
	// mode would have been a badge over an unguarded tool set. Wrapping is a nil
	// check and a call per invocation, and the alternative was a policy that
	// depends on a file existing to exist at all.
	out := make([]tool.Tool, 0, len(ts))
	for _, t := range ts {
		// Already guarded: wrapping again would be a second check and a second
		// entry in the refusal count for one call. It also lets main wrap a set
		// early — before the sub-agent is built from it — and wrap the whole
		// set again at the end without caring which tools came from where.
		if _, ok := t.(*guarded); ok {
			out = append(out, t)
			continue
		}
		c, ok := classify(t.Name())
		if !ok {
			return nil, fmt.Errorf("perm: tool %q has no permission class — add it to perm/classify.go", t.Name())
		}
		r, ok := t.(runnable)
		if !ok {
			return nil, fmt.Errorf("perm: tool %q cannot be guarded: it has no Declaration or Run", t.Name())
		}
		out = append(out, &guarded{runnable: r, class: c, set: s})
	}
	return out, nil
}

// guarded is the decorator. It embeds the tool rather than copying its methods,
// which is what makes `Declaration()` the inner tool's own: a decorator that
// rebuilt the schema would put a different declaration on the wire than the one
// the tool answers to, and the model would call arguments that do not exist.
// `TestTheGuardedToolKeepsItsDeclaration` is the guard.
//
// The cost of embedding an interface is that anything the inner tool implements
// outside `runnable` — a `ProcessRequest`, say — is not promoted. dmcode's tools
// do not implement one, and `WrapAll` refuses a tool that is not runnable rather
// than guarding it badly. A tool that grows such a method will show up as a
// failure to start, which is the right moment to decide what the wrapper owes it.
type guarded struct {
	runnable
	class Class
	set   *Set
}

// ProcessRequest is where the guard would have died quietly. The framework
// requires every tool in the set to implement it and then calls `Run` on
// whatever the tool filed in the request — and a function tool's own
// `ProcessRequest` is exactly `toolutils.PackTool(req, itself)`. Delegating to
// the inner tool would therefore put the *unguarded* tool on the wire: the
// decorator would exist, every unit test that called `Run` directly would pass,
// and no rule would ever run in a real session.
//
// So the wrapper packs itself. That is the whole of its ProcessRequest, which
// is faithful for the tools dmcode guards — they are function tools, and theirs
// is the same call. A tool that needs a different one has to be guarded at
// another layer rather than here.
//
// `TestTheGuardedToolIsWhatTheRequestCarries` is the guard on this guard.
func (g *guarded) ProcessRequest(_ agent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, g)
}

// AuthorizeShell checks a shell command a tool chooses for itself — a detected
// verify check or an auto_verify check — through the same deny/ask policy as
// the run_command decorator. A nil result means the command may run; a non-nil
// result is the refusal map (denied/do_not_retry/what_to_do) and counts as a
// refusal. Explicit commands passed to run_command or verify are already
// checked by the tool decorator, so callers must not ask this a second time.
func (s *Set) AuthorizeShell(ctx context.Context, tool, command string) map[string]any {
	return s.authorize(ctx, tool, Shell, []string{command})
}

// authorize is the policy verdict for one call, shared by the decorator and
// the commands a tool chooses on its own. Keeping one implementation means a
// detected check cannot get a different answer from the same rule than a
// run_command call would.
func (s *Set) authorize(ctx context.Context, tool string, action Action, resources []string) map[string]any {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if d := s.Check(action, resources...); d != nil {
		s.Refuse()
		// Text, not an error — see the package comment. The three fields are
		// the whole of what a model needs to stop: what was refused, that
		// asking again will be refused again, and what to do instead.
		return map[string]any{
			"denied":       d.Error(),
			"do_not_retry": true,
			"what_to_do":   "This is the user's own policy, not a transient failure. Do not call this tool again with the same arguments. Say what you wanted to do and why, and let the user change the rule if they agree.",
		}
	}
	if res, ok := s.Asks(action, resources...); ok {
		// A call the policy puts to the user runs only on a yes. No approver is
		// not a yes: it is a session where nobody can be asked, and the only
		// honest answer there is no.
		call := Call{Action: action, Tool: tool, Resource: res}
		approver := s.Approver()
		if approver == nil {
			s.Refuse()
			return map[string]any{
				"denied":       "refused: " + tool + " needs your confirmation here, and this session has no interface to ask you with",
				"do_not_retry": true,
				"what_to_do":   "This call is the user's decision, not yours. Do not call it again. Say what you wanted to run and why, and let the user run it, change the rule, or start a session that can ask.",
			}
		}
		if !approver(ctx, call) {
			s.Refuse()
			return map[string]any{
				"denied":       "refused by the user: " + describe(call),
				"do_not_retry": true,
				"what_to_do":   "The user saw this call and said no. Do not run it again and do not work around it. Carry on with what you can do without it, and say what that means for the task.",
			}
		}
	}
	return nil
}

func (g *guarded) Run(ctx agent.Context, args any) (map[string]any, error) {
	resources := g.resources(args)
	if refused := g.set.authorize(ctx, g.Name(), g.class.Action, resources); refused != nil {
		return refused, nil
	}
	return g.runnable.Run(ctx, args)
}

// describe is what the model is told it was refused: the command, not the
// tool — "run_command" alone names nothing the model can reason about.
func describe(c Call) string {
	if c.Resource == "" {
		return c.Tool
	}
	return c.Tool + ": " + c.Resource
}

// resources reads the arguments the class names. A missing argument yields the
// empty string rather than nothing, so an action-wide rule still reaches a call
// whose arguments the model left out — the tool will reject that call itself,
// and until it does, the policy has no business guessing.
func (g *guarded) resources(args any) []string {
	out := append([]string(nil), g.class.Fixed...)
	if len(g.class.Args) == 0 {
		return out
	}
	m, ok := args.(map[string]any)
	if !ok {
		return out
	}
	for _, name := range g.class.Args {
		out = append(out, stringsFrom(m[name])...)
	}
	return out
}

// stringsFrom is the one place a value becomes a resource. The framework hands
// the tool a map of decoded JSON, so a string and a list of strings are the two
// shapes that arrive; anything else is stringified rather than dropped, because
// a resource silently missing from the check is a call that runs unguarded.
func stringsFrom(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			switch s := e.(type) {
			case string:
				out = append(out, s)
			case nil:
			default:
				out = append(out, fmt.Sprint(s))
			}
		}
		return out
	default:
		return []string{fmt.Sprint(x)}
	}
}
