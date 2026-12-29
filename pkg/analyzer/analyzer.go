// Package analyzer provides an opt-in, zero-cost static analysis framework
// built strictly on the Go standard library (go/parser, go/ast, go/token).
//
// This package has zero cloud SDK and zero gotreesitter dependencies.
package analyzer

import "errors"

// FileInput supplies a single source file to an Analyzer.
type FileInput struct {
	Path    string
	Content []byte
}

// Finding represents a deterministic static analysis issue.
type Finding struct {
	Analyzer string `json:"analyzer"`
	RuleID   string `json:"rule_id"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	EndLine  int    `json:"end_line,omitempty"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Message  string `json:"message"`
	Snippet  string `json:"snippet,omitempty"`
}

// Analyzer inspects a single file and returns deterministic Findings.
type Analyzer interface {
	Name() string
	Analyze(file FileInput) ([]Finding, error)
}

// Registry runs a set of registered Analyzers across a batch of files.
type Registry struct {
	analyzers []Analyzer
}

// NewRegistry creates a Registry pre-populated with analyzers.
func NewRegistry(analyzers ...Analyzer) *Registry {
	r := &Registry{}
	for _, a := range analyzers {
		r.Register(a)
	}
	return r
}

// Register appends a non-nil Analyzer to the registry.
func (r *Registry) Register(a Analyzer) {
	if a == nil {
		return
	}
	r.analyzers = append(r.analyzers, a)
}

// RunAll executes every registered Analyzer across every supplied file in
// deterministic registration/input order. Errors are aggregated with
// errors.Join while still returning findings from files that succeeded.
func (r *Registry) RunAll(files []FileInput) ([]Finding, error) {
	var all []Finding
	var errs []error
	for _, a := range r.analyzers {
		for _, f := range files {
			findings, err := a.Analyze(f)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			all = append(all, findings...)
		}
	}
	return all, errors.Join(errs...)
}
