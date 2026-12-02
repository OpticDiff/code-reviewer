package model

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"google.golang.org/genai"
)

func TestGenaiSchemaToJSONSchema_ReviewStrict(t *testing.T) {
	raw := genaiSchemaToJSONSchema(ReviewResponseSchema(), true)
	wire, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(wire, &root); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	if root["type"] != "object" || root["additionalProperties"] != false {
		t.Fatalf("unexpected root schema object: %v", root)
	}

	findingsProp := root["properties"].(map[string]any)["findings"].(map[string]any)
	item := findingsProp["items"].(map[string]any)
	if item["additionalProperties"] != false {
		t.Errorf("finding additionalProperties = %v, want false", item["additionalProperties"])
	}

	props := item["properties"].(map[string]any)
	req := item["required"].([]any)
	if len(req) != len(props) {
		t.Errorf("strict required len = %d, want all %d properties", len(req), len(props))
	}

	for _, optField := range []string{"line", "old_line", "end_line", "rule_name", "suggestion", "code_snippet", "existing_code"} {
		prop := props[optField].(map[string]any)
		types, ok := prop["type"].([]any)
		if !ok || len(types) != 2 || types[1] != "null" {
			t.Errorf("optional field %q type = %v, want [<type>, \"null\"]", optField, prop["type"])
		}
	}

	for _, reqField := range []string{"file", "severity", "category", "title", "body"} {
		prop := props[reqField].(map[string]any)
		if _, isStr := prop["type"].(string); !isStr {
			t.Errorf("required field %q type = %T (%v), want non-null scalar string", reqField, prop["type"], prop["type"])
		}
	}

	sev := props["severity"].(map[string]any)
	if !reflect.DeepEqual(sev["enum"], []any{"CRITICAL", "HIGH", "MEDIUM", "LOW"}) {
		t.Errorf("severity.enum = %v, want %v", sev["enum"], ReviewSeverities)
	}

	// Verify parseReviewJSON cleanly parses a strict response containing explicit nulls.
	strictPayload := `{
		"summary": "looks good",
		"findings": [{
			"file": "a.go",
			"line": 12,
			"old_line": null,
			"end_line": null,
			"severity": "HIGH",
			"category": "bug",
			"rule_name": null,
			"title": "nil check",
			"body": "Guard pointer deref",
			"suggestion": null,
			"code_snippet": null,
			"existing_code": null
		}]
	}`
	res, err := parseReviewJSON(strictPayload)
	if err != nil {
		t.Fatalf("parseReviewJSON with explicit nulls: %v", err)
	}
	if len(res.Findings) != 1 || res.Findings[0].Line != 12 || res.Findings[0].OldLine != 0 {
		t.Errorf("parsed finding = %+v", res.Findings)
	}
}

func TestHTTPProvider_ResponseFormat(t *testing.T) {
	var captured []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		captured = append(captured, body)
		w.Header().Set("Content-Type", "application/json")
		if len(captured) == 2 {
			// Summarize call
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"t\",\"classification\":\"feat\",\"intent\":\"i\",\"risk_level\":\"low\"}"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"ok\",\"findings\":[]}"}}]}`))
	}))
	defer srv.Close()

	p, err := NewHTTPProvider(srv.URL+"/v1", "k", "gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	p.EnableResponseSchema()

	if _, err := p.Review(context.Background(), "sys", "diff"); err != nil {
		t.Fatalf("Review with schema: %v", err)
	}
	if _, err := p.Summarize(context.Background(), "sys", "diff"); err != nil {
		t.Fatalf("Summarize: %v", err)
	}

	pNoSchema, err := NewHTTPProvider(srv.URL+"/v1", "k", "gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pNoSchema.Review(context.Background(), "sys", "diff"); err != nil {
		t.Fatalf("Review without schema: %v", err)
	}

	if len(captured) != 3 {
		t.Fatalf("captured %d requests, want 3", len(captured))
	}

	rf, ok := captured[0]["response_format"].(map[string]any)
	if !ok || rf["type"] != "json_schema" {
		t.Fatalf("Review request[0].response_format = %v, want json_schema", captured[0]["response_format"])
	}
	js := rf["json_schema"].(map[string]any)
	if js["name"] != "code_review" || js["strict"] != true {
		t.Errorf("json_schema header = %v", js)
	}
	if _, hasRF := captured[1]["response_format"]; hasRF {
		t.Errorf("Summarize must omit response_format, got %v", captured[1]["response_format"])
	}
	if _, hasRF := captured[2]["response_format"]; hasRF {
		t.Errorf("Review without EnableResponseSchema must omit response_format, got %v", captured[2]["response_format"])
	}
}

func TestHTTPChatter_ResponseFormat(t *testing.T) {
	var captured []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		captured = append(captured, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"done\"}"}}]}`))
	}))
	defer srv.Close()

	p, err := NewHTTPProvider(srv.URL+"/v1", "k", "gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	p.EnableResponseSchema()
	chatter := NewHTTPChatter(p)
	hist := []*genai.Content{genai.NewContentFromText("hello", genai.RoleUser)}

	// 1. Object-rooted ResponseSchema -> json_schema
	if _, err := chatter.Chat(context.Background(), hist, &genai.GenerateContentConfig{
		ResponseSchema: &genai.Schema{
			Type:       genai.TypeObject,
			Properties: map[string]*genai.Schema{"action": {Type: genai.TypeString}},
			Required:   []string{"action"},
		},
	}); err != nil {
		t.Fatalf("object schema chat: %v", err)
	}

	// 2. Bare AnyOf ResponseSchema -> json_object fallback
	if _, err := chatter.Chat(context.Background(), hist, &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema: &genai.Schema{
			AnyOf: []*genai.Schema{
				{Type: genai.TypeObject, Properties: map[string]*genai.Schema{"action": {Type: genai.TypeString}}},
			},
		},
	}); err != nil {
		t.Fatalf("anyOf schema chat: %v", err)
	}

	// 3. No schema & no JSON MIME -> omitted
	if _, err := chatter.Chat(context.Background(), hist, nil); err != nil {
		t.Fatalf("plain chat: %v", err)
	}

	// 4. DisableResponseSchema (--response-schema=false) -> omitted even with ResponseSchema set
	pDisabled, err := NewHTTPProvider(srv.URL+"/v1", "k", "gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHTTPChatter(pDisabled).Chat(context.Background(), hist, &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema: &genai.Schema{
			Type:       genai.TypeObject,
			Properties: map[string]*genai.Schema{"action": {Type: genai.TypeString}},
		},
	}); err != nil {
		t.Fatalf("schema-disabled chat: %v", err)
	}

	if rf0 := captured[0]["response_format"].(map[string]any); rf0["type"] != "json_schema" {
		t.Errorf("request[0].response_format.type = %v, want json_schema", rf0["type"])
	}
	if rf1 := captured[1]["response_format"].(map[string]any); rf1["type"] != "json_object" {
		t.Errorf("request[1].response_format.type = %v, want json_object", rf1["type"])
	}
	if _, exists := captured[2]["response_format"]; exists {
		t.Errorf("request[2] must omit response_format, got %v", captured[2]["response_format"])
	}
	if _, exists := captured[3]["response_format"]; exists {
		t.Errorf("request[3] must omit response_format when EnableResponseSchema is false, got %v", captured[3]["response_format"])
	}
}

func TestReviewResponseFormat_EmbeddedOpenAIStrict(t *testing.T) {
	rf := reviewResponseFormat()
	if rf == nil || rf.Type != "json_schema" || rf.JSONSchema == nil {
		t.Fatalf("unexpected reviewResponseFormat: %+v", rf)
	}
	if rf.JSONSchema.Name != "code_review" || !rf.JSONSchema.Strict {
		t.Errorf("json_schema metadata = %+v", rf.JSONSchema)
	}

	root := rf.JSONSchema.Schema
	if root["type"] != "object" || root["additionalProperties"] != false {
		t.Fatalf("unexpected root schema: %v", root)
	}
	rootReq, _ := root["required"].([]any)
	if !reflect.DeepEqual(rootReq, []any{"summary", "findings"}) {
		t.Errorf("root required = %v, want [summary findings]", rootReq)
	}

	rootProps := root["properties"].(map[string]any)
	findingsItems := rootProps["findings"].(map[string]any)["items"].(map[string]any)
	if findingsItems["$ref"] != "#/$defs/Finding" {
		t.Errorf("findings.items.$ref = %v, want #/$defs/Finding", findingsItems["$ref"])
	}

	defs := root["$defs"].(map[string]any)
	finding := defs["Finding"].(map[string]any)
	if finding["additionalProperties"] != false {
		t.Errorf("Finding.additionalProperties = %v, want false", finding["additionalProperties"])
	}

	props := finding["properties"].(map[string]any)
	for hidden := range reviewerSetFindingFields {
		if _, exists := props[hidden]; exists {
			t.Errorf("OUTPUT_ONLY field %q must not appear in strict Finding schema", hidden)
		}
	}

	req := finding["required"].([]any)
	if len(req) != len(props) {
		t.Errorf("strict required len = %d, want all %d properties", len(req), len(props))
	}

	for _, optField := range []string{"line", "old_line", "end_line", "rule_name", "suggestion", "code_snippet", "existing_code"} {
		prop := props[optField].(map[string]any)
		types, ok := prop["type"].([]any)
		if !ok || len(types) != 2 || types[1] != "null" {
			t.Errorf("optional field %q type = %v, want [<type>, \"null\"]", optField, prop["type"])
		}
	}

	for _, reqField := range []string{"file", "severity", "category", "title", "body"} {
		prop := props[reqField].(map[string]any)
		if _, isStr := prop["type"].(string); !isStr {
			t.Errorf("required field %q type = %T (%v), want non-null scalar string", reqField, prop["type"], prop["type"])
		}
	}

	sev := props["severity"].(map[string]any)
	if !reflect.DeepEqual(sev["enum"], []any{"CRITICAL", "HIGH", "MEDIUM", "LOW"}) {
		t.Errorf("severity.enum = %v, want %v", sev["enum"], ReviewSeverities)
	}

	// Mutating the returned map must not leak across calls.
	root["required"] = []any{"mutated"}
	rf2 := reviewResponseFormat()
	if !reflect.DeepEqual(rf2.JSONSchema.Schema["required"], []any{"summary", "findings"}) {
		t.Errorf("reviewResponseFormat reused shared map: %v", rf2.JSONSchema.Schema["required"])
	}
}
