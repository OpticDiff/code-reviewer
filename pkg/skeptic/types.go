// Package skeptic provides provider-agnostic 3-tier verification types,
// orchestration, overflow policy enforcement, and prompt framing for code
// review findings.
//
// Findings are never mutated or rewritten by this package; verification
// outcomes are returned strictly as Annotation records.
package skeptic

import (
	"fmt"
	"slices"
	"strings"
)

const (
	// DefaultMaxCandidates is the default maximum number of S2a+S2b findings
	// sent to the skeptic verifier in a single pass.
	DefaultMaxCandidates = 8

	// DefaultMaxHolding is the default cap on findings placed in the "holding"
	// state (both inconclusive and overflow high-severity S2b findings).
	DefaultMaxHolding = 3

	// EventBudgetExceeded is emitted when candidate count exceeds MaxCandidates.
	EventBudgetExceeded = "skeptic_budget_exceeded"

	// NoteOverflowUnverified marks S2b findings downgraded due to overflow.
	NoteOverflowUnverified = "overflow_unverified"
)

// Tier classifies a finding's skeptic verification policy.
type Tier string

const (
	// TierS0 bypasses the LLM verifier completely (deterministic/info/low).
	TierS0 Tier = "S0"
	// TierS1 bypasses the LLM verifier completely (medium / non-blocking).
	TierS1 Tier = "S1"
	// TierS2a covers NonSuppressible and cross-file compliance findings:
	// annotate / needs_human only, never silently dropped.
	TierS2a Tier = "S2a"
	// TierS2b covers proof-to-KEEP findings: refuted requires cited
	// counter-evidence; inconclusive or budget-exhausted findings enter
	// holding (capped at MaxHolding) or remain unverified_blocking.
	TierS2b Tier = "S2b"
)

// IsValid reports whether t is a recognized Tier value.
func (t Tier) IsValid() bool {
	switch t {
	case TierS0, TierS1, TierS2a, TierS2b:
		return true
	default:
		return false
	}
}

// Status is a closed-enum verification outcome recorded on an Annotation.
type Status string

const (
	StatusConfirmed          Status = "confirmed"
	StatusRefuted            Status = "refuted"
	StatusNeedsHuman         Status = "needs_human"
	StatusInconclusive       Status = "inconclusive"
	StatusUnverifiedBlocking Status = "unverified_blocking"
	StatusHolding            Status = "holding"
	StatusBypassed           Status = "bypassed"
)

var allStatuses = []Status{
	StatusConfirmed,
	StatusRefuted,
	StatusNeedsHuman,
	StatusInconclusive,
	StatusUnverifiedBlocking,
	StatusHolding,
	StatusBypassed,
}

// ValidStatuses returns a copy of the closed Status enum values.
func ValidStatuses() []Status {
	return slices.Clone(allStatuses)
}

// IsValid reports whether s is a member of the closed Status enum.
func (s Status) IsValid() bool {
	return slices.Contains(allStatuses, s)
}

// ParseStatus parses a raw string into a closed-enum Status.
func ParseStatus(raw string) (Status, error) {
	s := Status(strings.ToLower(strings.TrimSpace(raw)))
	if !s.IsValid() {
		return "", fmt.Errorf("invalid skeptic status %q", raw)
	}
	return s, nil
}

// Disposition indicates how downstream renderers should treat an annotated
// finding without mutating the Finding itself.
type Disposition string

const (
	DispositionBlocking   Disposition = "blocking"
	DispositionAdvisory   Disposition = "advisory"
	DispositionHolding    Disposition = "holding"
	DispositionNeedsHuman Disposition = "needs_human"
	DispositionBypassed   Disposition = "bypassed"
)

// Finding is the immutable review finding input passed to the skeptic.
// Message, Remediation, Suggestion, File, and Line are never mutated.
type Finding struct {
	ID              string  `json:"id"`
	File            string  `json:"file"`
	Line            int     `json:"line"`
	Severity        string  `json:"severity"`
	Category        string  `json:"category,omitempty"`
	RuleID          string  `json:"rule_id,omitempty"`
	Message         string  `json:"message"`
	Remediation     string  `json:"remediation,omitempty"`
	Suggestion      string  `json:"suggestion,omitempty"`
	NonSuppressible bool    `json:"non_suppressible,omitempty"`
	CrossFile       bool    `json:"cross_file,omitempty"`
	Centrality      float64 `json:"centrality,omitempty"`
	Tier            Tier    `json:"tier,omitempty"`
}

// Annotation records the skeptic verdict for a Finding without modifying it.
type Annotation struct {
	FindingID      string      `json:"finding_id"`
	Tier           Tier        `json:"tier"`
	Status         Status      `json:"status"`
	Disposition    Disposition `json:"disposition"`
	EvidenceRefs   []string    `json:"evidence_refs,omitempty"`
	Note           string      `json:"note,omitempty"`
	BudgetExceeded bool        `json:"budget_exceeded,omitempty"`
}

// Verdict is returned by a provider-agnostic Verifier for each evaluated finding.
type Verdict struct {
	Status       Status   `json:"status"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	Note         string   `json:"note,omitempty"`
}

// ToolResult represents untrusted repository inspection output to be framed
// inside the skeptic prompt user turn.
type ToolResult struct {
	Tool    string `json:"tool"`
	Content string `json:"content"`
}

// Config configures skeptic candidate and holding caps.
type Config struct {
	MaxCandidates int
	MaxHolding    int
}

func (c Config) normalized() Config {
	if c.MaxCandidates <= 0 {
		c.MaxCandidates = DefaultMaxCandidates
	}
	if c.MaxHolding <= 0 {
		c.MaxHolding = DefaultMaxHolding
	}
	return c
}

// Result contains the unmodified input findings alongside 1:1 aligned
// Annotations and orchestration events.
type Result struct {
	Findings     []Finding
	Annotations  []Annotation
	Events       []string
	Evaluated    int
	HoldingCount int
}
