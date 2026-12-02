package model

import (
	"sort"

	"google.golang.org/genai"
)

type chatResponseFormat struct {
	Type       string              `json:"type"`
	JSONSchema *chatResponseSchema `json:"json_schema,omitempty"`
}

type chatResponseSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict,omitempty"`
	Schema map[string]any `json:"schema"`
}

// genaiSchemaToJSONSchema converts a Vertex AI *genai.Schema into an OpenAI/Anthropic
// compatible JSON Schema map. When strict is true, every object sets
// additionalProperties: false, lists every property in required, and wraps
// optional properties to accept JSON null.
func genaiSchemaToJSONSchema(s *genai.Schema, strict bool) map[string]any {
	if s == nil {
		return nil
	}
	out := make(map[string]any)
	switch s.Type {
	case genai.TypeObject:
		out["type"] = "object"
	case genai.TypeArray:
		out["type"] = "array"
	case genai.TypeString:
		out["type"] = "string"
	case genai.TypeInteger:
		out["type"] = "integer"
	case genai.TypeNumber:
		out["type"] = "number"
	case genai.TypeBoolean:
		out["type"] = "boolean"
	}

	if s.Description != "" {
		out["description"] = s.Description
	}
	if len(s.Enum) > 0 {
		enumCopy := make([]string, len(s.Enum))
		copy(enumCopy, s.Enum)
		out["enum"] = enumCopy
	}
	if len(s.AnyOf) > 0 {
		branches := make([]any, 0, len(s.AnyOf))
		for _, branch := range s.AnyOf {
			branches = append(branches, genaiSchemaToJSONSchema(branch, strict))
		}
		out["anyOf"] = branches
	}
	if s.Items != nil {
		out["items"] = genaiSchemaToJSONSchema(s.Items, strict)
	}

	if s.Type == genai.TypeObject || len(s.Properties) > 0 {
		orderedKeys := make([]string, 0, len(s.Properties))
		seen := make(map[string]bool, len(s.Properties))
		for _, k := range s.PropertyOrdering {
			if _, ok := s.Properties[k]; ok && !seen[k] {
				orderedKeys = append(orderedKeys, k)
				seen[k] = true
			}
		}
		var rem []string
		for k := range s.Properties {
			if !seen[k] {
				rem = append(rem, k)
			}
		}
		sort.Strings(rem)
		orderedKeys = append(orderedKeys, rem...)

		reqSet := make(map[string]bool, len(s.Required))
		for _, r := range s.Required {
			reqSet[r] = true
		}

		props := make(map[string]any, len(s.Properties))
		for _, k := range orderedKeys {
			child := genaiSchemaToJSONSchema(s.Properties[k], strict)
			if strict && !reqSet[k] {
				child = makeSchemaNullable(child)
			}
			props[k] = child
		}
		out["properties"] = props
		out["additionalProperties"] = false
		if strict {
			out["required"] = orderedKeys
		} else if len(s.Required) > 0 {
			reqCopy := make([]string, len(s.Required))
			copy(reqCopy, s.Required)
			out["required"] = reqCopy
		}
	}

	return out
}

func makeSchemaNullable(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	_, hasEnum := schema["enum"]
	_, hasAnyOf := schema["anyOf"]
	_, hasRef := schema["$ref"]

	if !hasEnum && !hasAnyOf && !hasRef {
		switch t := schema["type"].(type) {
		case string:
			if t != "null" {
				schema["type"] = []string{t, "null"}
			}
			return schema
		case []string:
			for _, v := range t {
				if v == "null" {
					return schema
				}
			}
			schema["type"] = append(t, "null")
			return schema
		}
	}

	if anyOf, ok := schema["anyOf"].([]any); ok {
		for _, b := range anyOf {
			if m, ok := b.(map[string]any); ok && m["type"] == "null" {
				return schema
			}
		}
		schema["anyOf"] = append(anyOf, map[string]any{"type": "null"})
		return schema
	}

	desc, hasDesc := schema["description"]
	if hasDesc {
		delete(schema, "description")
	}
	wrapped := map[string]any{
		"anyOf": []any{
			schema,
			map[string]any{"type": "null"},
		},
	}
	if hasDesc {
		wrapped["description"] = desc
	}
	return wrapped
}

func reviewResponseFormat() *chatResponseFormat {
	return &chatResponseFormat{
		Type: "json_schema",
		JSONSchema: &chatResponseSchema{
			Name:   "code_review",
			Strict: true,
			Schema: mustUnmarshalJSONSchemaMap(reviewResponseOpenAIStrictSchemaJSON),
		},
	}
}

func responseFormatFromGenaiConfig(cfg *genai.GenerateContentConfig) *chatResponseFormat {
	if cfg == nil {
		return nil
	}
	if cfg.ResponseSchema != nil && cfg.ResponseSchema.Type == genai.TypeObject {
		return &chatResponseFormat{
			Type: "json_schema",
			JSONSchema: &chatResponseSchema{
				Name:   "agent_response",
				Strict: true,
				Schema: genaiSchemaToJSONSchema(cfg.ResponseSchema, true),
			},
		}
	}
	if cfg.ResponseSchema != nil || cfg.ResponseMIMEType == "application/json" {
		return &chatResponseFormat{Type: "json_object"}
	}
	return nil
}
