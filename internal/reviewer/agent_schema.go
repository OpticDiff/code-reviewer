package reviewer

import (
	"google.golang.org/genai"

	"github.com/OpticDiff/code-reviewer/v2/internal/model"
)

// agentResponseSchema constrains the refinement model to the JSON protocol
// described in the system prompt. The prompt alone is not enough: a model may
// read the tool descriptions as function signatures and attempt a native
// function call, which the API answers with finish reason
// MALFORMED_FUNCTION_CALL and no content. ResponseMIMEType and ToolConfig mode
// NONE do not prevent this; constrained decoding against a schema does.
//
// The root must be a bare AnyOf: the API rejects any other field beside it.
// Without withTools the tool branches are left out, which forces the final
// turn to answer instead of asking for more context.
func agentResponseSchema(withTools bool) *genai.Schema {
	str := &genai.Schema{Type: genai.TypeString}
	num := &genai.Schema{Type: genai.TypeInteger}

	toolBranch := func(name string, required []string, args map[string]*genai.Schema) *genai.Schema {
		return &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				"action": {Type: genai.TypeString, Enum: []string{"tool"}},
				"tool":   {Type: genai.TypeString, Enum: []string{name}},
				"args":   {Type: genai.TypeObject, Properties: args, Required: required},
			},
			Required:         []string{"action", "tool", "args"},
			PropertyOrdering: []string{"action", "tool", "args"},
		}
	}

	var branches []*genai.Schema
	if withTools {
		branches = append(branches,
			toolBranch("read_file", []string{"path"}, map[string]*genai.Schema{"path": str, "start_line": num, "end_line": num}),
			toolBranch("find_definition", []string{"symbol"}, map[string]*genai.Schema{"symbol": str}),
			toolBranch("list_directory", []string{"path"}, map[string]*genai.Schema{"path": str}),
		)
	}
	return &genai.Schema{AnyOf: append(branches,
		&genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				"action":   {Type: genai.TypeString, Enum: []string{"findings"}},
				"findings": {Type: genai.TypeArray, Items: findingSchema()},
			},
			Required:         []string{"action", "findings"},
			PropertyOrdering: []string{"action", "findings"},
		},
		&genai.Schema{
			Type:       genai.TypeObject,
			Properties: map[string]*genai.Schema{"action": {Type: genai.TypeString, Enum: []string{"done"}}},
			Required:   []string{"action"},
		},
	)}
}

// findingSchema mirrors model.Finding's JSON fields using the canonical proto
// contract. A refined finding replaces the initial one, so a field missing
// here would be dropped from the result. Location and content fields are
// required: the API treats any other field as optional, and a refined finding
// without its line or old_line no longer matches its initial finding, which
// would silently dismiss it.
func findingSchema() *genai.Schema {
	s := model.RefinementFindingSchema()
	s.Required = []string{"file", "line", "old_line", "severity", "category", "title", "body"}
	return s
}
