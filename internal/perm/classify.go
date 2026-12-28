package perm

import "sort"

// The class of every tool dmcode ships. Each entry answers two questions: which
// action a rule must name to reach this tool, and which arguments name the thing
// the rule is about. The second is a list because a call may name more than one
// resource — `read_files` takes several paths, `move_file` a source and a
// destination — and a call is refused if any of them is.
//
// This table is a specification, not a snapshot: `TestEveryShippedToolIsClassified`
// builds the real tool set and fails if a tool is missing here, and
// `WrapAll` refuses to start the session rather than leave a tool unguarded.
// Both exist because a rule that silently does not apply to a new tool is a
// hole, and the only place to notice it is where nobody looks.

// Class is the action and the arguments that name a tool's resource.
type Class struct {
	Action Action
	// Args are the arguments whose values are the resources. Empty means the
	// tool is about no particular thing, and only an action-wide rule can
	// reach it.
	Args []string
	// Fixed are resource strings that apply to every call of the tool,
	// whatever its arguments. MCP tools use this for "server/tool", so a rule
	// can name one server's one tool without knowing its JSON schema.
	Fixed []string
}

var classes = map[string]Class{
	// Reading. `grep` and `glob` look over the tree, so the path they start
	// from is the thing a rule names; a pattern is not a place.
	"read_file":   {Action: Read, Args: []string{"path"}},
	"read_files":  {Action: Read, Args: []string{"paths"}},
	"list_dir":    {Action: Read, Args: []string{"path"}},
	"grep":        {Action: Read, Args: []string{"path"}},
	"glob":        {Action: Read, Args: []string{"pattern"}},
	"project_map": {Action: Read},
	"rag_index":   {Action: Read},
	"rag_search":  {Action: Read},
	"git_status":  {Action: Read},
	"git_diff":    {Action: Read},
	// A skill is a file this machine holds, read on the agent's initiative.
	"skill": {Action: Read, Args: []string{"id"}},

	// The language server questions read the tree through a server process
	// that cannot write it; the file named is the resource a rule is about.
	"lsp_diagnostics": {Action: Read, Args: []string{"path"}},
	"lsp_definition":  {Action: Read, Args: []string{"path"}},
	"lsp_references":  {Action: Read, Args: []string{"path"}},

	// Editing. `apply_patch` names no file it can be judged by before it is
	// parsed — the diff does — so it is reachable only by an action-wide rule.
	"write_file":  {Action: Edit, Args: []string{"path"}},
	"edit_file":   {Action: Edit, Args: []string{"path"}},
	"apply_patch": {Action: Edit},
	"move_file":   {Action: Edit, Args: []string{"source", "destination"}},
	"delete_file": {Action: Edit, Args: []string{"path"}},

	// The shell. The command is the resource, which is what makes
	// `git push*` a rule somebody can write.
	"run_command":    {Action: Shell, Args: []string{"command"}},
	"verify":         {Action: Shell, Args: []string{"command"}},
	"command_output": {Action: Shell},

	"web_search": {Action: Web, Args: []string{"query"}},
	"fetch_url":  {Action: Web, Args: []string{"url"}},

	// Delegation itself is the reach: the sub-agent gets its own instrument set
	// and the parent cannot see what it reads, so a rule names the action and
	// not a prompt the model wrote.
	"sub_agent": {Action: Subagent},

	"ask_user":    {Action: UI},
	"todo_write":  {Action: UI},
	"todo_set":    {Action: UI},
	"todo_read":   {Action: UI},
	"switch_mode": {Action: UI},
}

// Classify returns the class of a tool. The second result is false for a tool
// nobody has decided about, and that is a startup error rather than a default:
// a wrong default here would either lock a user out of a tool they never
// mentioned or let a blanket deny miss it.
func Classify(name string) (Class, bool) {
	c, ok := classes[name]
	return c, ok
}

// ClassifyMCP is the class of a tool an MCP server offers. An external tool's
// arguments are not a dmcode resource path, so the resource is always
// "server/tool"; the rule can name it exactly, by server wildcard, or by
// action-wide "*".
func ClassifyMCP(server, tool string) Class {
	return Class{
		Action: MCP,
		Fixed:  []string{server + "/" + tool},
	}
}

// Classified is the sorted list of tools the table knows, for a report.
func Classified() []string {
	out := make([]string, 0, len(classes))
	for name := range classes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
