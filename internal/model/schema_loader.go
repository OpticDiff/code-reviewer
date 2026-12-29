package model

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/genai"
)

//go:embed schemas/review_response_gemini.schema.json
var reviewResponseGeminiSchemaJSON []byte

//go:embed schemas/review_response_openai_strict.schema.json
var reviewResponseOpenAIStrictSchemaJSON []byte

//go:embed schemas/finding_full_gemini.schema.json
var findingFullGeminiSchemaJSON []byte

func mustUnmarshalJSONSchemaMap(raw []byte) map[string]any {
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("model: invalid embedded JSON schema: %v", err))
	}
	return out
}

func jsonSchemaToGenaiSchema(raw []byte) *genai.Schema {
	s, err := parseJSONSchemaToGenaiSchema(raw)
	if err != nil {
		panic(fmt.Sprintf("model: invalid embedded genai JSON schema: %v", err))
	}
	return s
}

func parseJSONSchemaToGenaiSchema(raw []byte) (*genai.Schema, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("unmarshaling JSON schema: %w", err)
	}
	var defs map[string]any
	if rawDefs, ok := root["$defs"]; ok {
		var isMap bool
		defs, isMap = rawDefs.(map[string]any)
		if !isMap {
			return nil, fmt.Errorf("invalid $defs section: expected object")
		}
	}
	return convertJSONSchemaNode(root, defs, make(map[string]bool))
}

func convertJSONSchemaNode(node, defs map[string]any, visiting map[string]bool) (*genai.Schema, error) {
	if node == nil {
		return nil, fmt.Errorf("nil schema node")
	}
	if ref, ok := node["$ref"].(string); ok {
		defKey, hasPrefix := strings.CutPrefix(ref, "#/$defs/")
		if !hasPrefix || defKey == "" {
			return nil, fmt.Errorf("unsupported schema $ref %q", ref)
		}
		if visiting[defKey] {
			return nil, fmt.Errorf("cyclic schema $ref %q", ref)
		}
		targetRaw, exists := defs[defKey]
		if !exists {
			return nil, fmt.Errorf("unresolved schema $ref %q", ref)
		}
		targetNode, ok := targetRaw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid $defs entry %q", defKey)
		}
		visiting[defKey] = true
		resolved, err := convertJSONSchemaNode(targetNode, defs, visiting)
		delete(visiting, defKey)
		if err != nil {
			return nil, err
		}
		if desc, ok := node["description"].(string); ok && desc != "" {
			resolved.Description = desc
		}
		return resolved, nil
	}

	s := &genai.Schema{}

	if rawType, ok := node["type"]; ok {
		switch tv := rawType.(type) {
		case string:
			s.Type = mapJSONSchemaType(tv)
		case []any:
			for _, item := range tv {
				str, ok := item.(string)
				if !ok {
					continue
				}
				if str == "null" {
					nullable := true
					s.Nullable = &nullable
					continue
				}
				if s.Type == "" {
					s.Type = mapJSONSchemaType(str)
				}
			}
		}
	}

	if desc, ok := node["description"].(string); ok {
		s.Description = desc
	}
	if format, ok := node["format"].(string); ok {
		s.Format = format
	}
	if pattern, ok := node["pattern"].(string); ok {
		s.Pattern = pattern
	}
	if enumVals, ok := node["enum"].([]any); ok {
		s.Enum = toStringSlice(enumVals)
	}
	if reqVals, ok := node["required"].([]any); ok {
		s.Required = toStringSlice(reqVals)
	}
	if orderVals, ok := node["propertyOrdering"].([]any); ok {
		s.PropertyOrdering = toStringSlice(orderVals)
	}

	if v, ok := node["minimum"].(float64); ok {
		s.Minimum = &v
	}
	if v, ok := node["maximum"].(float64); ok {
		s.Maximum = &v
	}
	if v, ok := node["minLength"].(float64); ok {
		iv := int64(v)
		s.MinLength = &iv
	}
	if v, ok := node["maxLength"].(float64); ok {
		iv := int64(v)
		s.MaxLength = &iv
	}
	if v, ok := node["minItems"].(float64); ok {
		iv := int64(v)
		s.MinItems = &iv
	}
	if v, ok := node["maxItems"].(float64); ok {
		iv := int64(v)
		s.MaxItems = &iv
	}

	if rawItems, ok := node["items"]; ok {
		itemsNode, ok := rawItems.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid items node: expected object")
		}
		itemsSchema, err := convertJSONSchemaNode(itemsNode, defs, visiting)
		if err != nil {
			return nil, fmt.Errorf("converting items schema: %w", err)
		}
		s.Items = itemsSchema
	}

	if rawProps, ok := node["properties"]; ok {
		propsMap, ok := rawProps.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid properties node: expected object")
		}
		s.Properties = make(map[string]*genai.Schema, len(propsMap))
		for k, rawProp := range propsMap {
			propNode, ok := rawProp.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid property %q: expected object", k)
			}
			propSchema, err := convertJSONSchemaNode(propNode, defs, visiting)
			if err != nil {
				return nil, fmt.Errorf("converting property %q: %w", k, err)
			}
			s.Properties[k] = propSchema
		}
	}

	if rawAnyOf, ok := node["anyOf"]; ok {
		branches, ok := rawAnyOf.([]any)
		if !ok {
			return nil, fmt.Errorf("invalid anyOf node: expected array")
		}
		s.AnyOf = make([]*genai.Schema, 0, len(branches))
		for i, rawBranch := range branches {
			branchNode, ok := rawBranch.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid anyOf[%d]: expected object", i)
			}
			branchSchema, err := convertJSONSchemaNode(branchNode, defs, visiting)
			if err != nil {
				return nil, fmt.Errorf("converting anyOf[%d]: %w", i, err)
			}
			s.AnyOf = append(s.AnyOf, branchSchema)
		}
	}

	return s, nil
}

func mapJSONSchemaType(t string) genai.Type {
	switch t {
	case "object":
		return genai.TypeObject
	case "array":
		return genai.TypeArray
	case "string":
		return genai.TypeString
	case "integer":
		return genai.TypeInteger
	case "number":
		return genai.TypeNumber
	case "boolean":
		return genai.TypeBoolean
	default:
		return genai.TypeUnspecified
	}
}

func toStringSlice(vals []any) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
