package model

import "google.golang.org/genai"

// ReviewSeverities are the severity values the review accepts, in the order
// the prompt lists them. They are the enum of the response schema's severity.
var ReviewSeverities = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW"}

// reviewerSetFindingFields are the JSON fields of Finding that the reviewer
// fills in after the model answers. The model is not asked for them, so the
// response schema leaves them out via OUTPUT_ONLY in proto/reviewer/v1/review.proto.
var reviewerSetFindingFields = map[string]string{
	"rule_source":  "set from the rule that matched",
	"rule_file":    "set from the rule that matched",
	"rule_url":     "set from the rule that matched",
	"fingerprint":  "computed by the reviewer",
	"anchor":       "computed by the reviewer",
	"anchor_lines": "computed by the reviewer",
}

// ReviewResponseSchema describes the JSON object the built-in review prompt
// asks for (see OUTPUT FORMAT in the prompt) and parseReviewJSON reads: a
// summary and a list of findings.
//
// The returned schema is derived from proto/reviewer/v1/review.proto
// (ModelReviewResponse) via proto2type, excluding OUTPUT_ONLY fields.
//
// The schema fits the built-in prompt only. A custom prompt defines its own
// shape in prose, so the caller must not send this schema with one.
func ReviewResponseSchema() *genai.Schema {
	return jsonSchemaToGenaiSchema(reviewResponseGeminiSchemaJSON)
}

// RefinementFindingSchema returns the full Finding schema derived from
// proto/reviewer/v1/review.proto, including OUTPUT_ONLY fields carried through
// the refinement loop. Callers receive a fresh copy on every call.
func RefinementFindingSchema() *genai.Schema {
	return jsonSchemaToGenaiSchema(findingFullGeminiSchemaJSON)
}
