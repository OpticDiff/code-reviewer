package skeptic

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Verifier evaluates a bounded batch of candidate findings and returns one
// Verdict per input finding in the same order.
type Verifier interface {
	Verify(ctx context.Context, findings []Finding) ([]Verdict, error)
}

// ClassifyTier determines the skeptic tier for a finding when no explicit valid
// Tier override is supplied.
func ClassifyTier(f Finding) Tier {
	if f.Tier.IsValid() {
		return f.Tier
	}
	if f.NonSuppressible || f.CrossFile {
		return TierS2a
	}
	switch normalizedSeverity(f.Severity) {
	case "critical", "high":
		return TierS2b
	case "medium":
		return TierS1
	default:
		return TierS0
	}
}

// Run executes the 3-tier skeptic verification policy over findings.
//
// Input findings are never mutated or rewritten: Result.Findings holds an exact
// copy of the original findings and Result.Annotations holds 1:1 aligned
// Annotation records.
func Run(ctx context.Context, cfg Config, verifier Verifier, findings []Finding) Result {
	cfg = cfg.normalized()

	res := Result{
		Findings:    slices.Clone(findings),
		Annotations: make([]Annotation, len(findings)),
	}

	type candidate struct {
		idx  int
		tier Tier
	}

	var candidates []candidate
	for i, f := range findings {
		tier := ClassifyTier(f)
		if tier == TierS0 || tier == TierS1 {
			res.Annotations[i] = Annotation{
				FindingID:   f.ID,
				Tier:        tier,
				Status:      StatusBypassed,
				Disposition: DispositionBypassed,
			}
			continue
		}
		candidates = append(candidates, candidate{idx: i, tier: tier})
	}

	// Partition with S2a priority first, then rank:
	// critical -> NonSuppressible -> high -> centrality desc -> original order.
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		if a.tier != b.tier {
			if a.tier == TierS2a {
				return -1
			}
			return 1
		}
		fa, fb := findings[a.idx], findings[b.idx]
		if ra, rb := severityRank(fa.Severity), severityRank(fb.Severity); ra != rb {
			return ra - rb
		}
		if fa.NonSuppressible != fb.NonSuppressible {
			if fa.NonSuppressible {
				return -1
			}
			return 1
		}
		if fa.Centrality != fb.Centrality {
			if fa.Centrality > fb.Centrality {
				return -1
			}
			return 1
		}
		return a.idx - b.idx
	})

	if len(candidates) > cfg.MaxCandidates {
		res.Events = append(res.Events, EventBudgetExceeded)
	}

	evalCount := len(candidates)
	if evalCount > cfg.MaxCandidates {
		evalCount = cfg.MaxCandidates
	}

	toEval := candidates[:evalCount]
	overflow := candidates[evalCount:]

	// Evaluate in-budget candidates via verifier.
	var verdicts []Verdict
	var verifyErr error
	if len(toEval) > 0 {
		batch := make([]Finding, len(toEval))
		for i, c := range toEval {
			batch[i] = findings[c.idx]
		}
		if verifier == nil {
			verifyErr = fmt.Errorf("skeptic verifier is nil")
		} else {
			verdicts, verifyErr = verifier.Verify(ctx, batch)
			if verifyErr == nil && len(verdicts) != len(batch) {
				verifyErr = fmt.Errorf("skeptic verifier returned %d verdicts for %d findings", len(verdicts), len(batch))
			}
		}
	}

	holdingCount := 0
	applyHolding := func(f Finding, tier Tier, refs []string, note string, exceeded bool) Annotation {
		if holdingCount < cfg.MaxHolding {
			holdingCount++
			return Annotation{
				FindingID:      f.ID,
				Tier:           tier,
				Status:         StatusHolding,
				Disposition:    DispositionHolding,
				EvidenceRefs:   slices.Clone(refs),
				Note:           note,
				BudgetExceeded: exceeded,
			}
		}
		fullNote := "holding_cap_reached"
		if note != "" {
			fullNote = note + "; " + fullNote
		}
		return Annotation{
			FindingID:      f.ID,
			Tier:           tier,
			Status:         StatusUnverifiedBlocking,
			Disposition:    DispositionBlocking,
			EvidenceRefs:   slices.Clone(refs),
			Note:           fullNote,
			BudgetExceeded: exceeded,
		}
	}

	for i, c := range toEval {
		f := findings[c.idx]
		if verifyErr != nil {
			if c.tier == TierS2a {
				res.Annotations[c.idx] = Annotation{
					FindingID:      f.ID,
					Tier:           TierS2a,
					Status:         StatusNeedsHuman,
					Disposition:    DispositionNeedsHuman,
					Note:           verifyErr.Error(),
					BudgetExceeded: true,
				}
				continue
			}
			// S2b verification error: proof-to-KEEP.
			if normalizedSeverity(f.Severity) == "critical" {
				res.Annotations[c.idx] = Annotation{
					FindingID:      f.ID,
					Tier:           TierS2b,
					Status:         StatusUnverifiedBlocking,
					Disposition:    DispositionBlocking,
					Note:           verifyErr.Error(),
					BudgetExceeded: true,
				}
			} else {
				res.Annotations[c.idx] = applyHolding(f, TierS2b, nil, verifyErr.Error(), true)
			}
			continue
		}

		v := verdicts[i]
		if c.tier == TierS2a {
			// S2a: annotate / needs_human ONLY — never silent drop or refute!
			switch v.Status {
			case StatusConfirmed:
				res.Annotations[c.idx] = Annotation{
					FindingID:    f.ID,
					Tier:         TierS2a,
					Status:       StatusConfirmed,
					Disposition:  DispositionBlocking,
					EvidenceRefs: slices.Clone(v.EvidenceRefs),
					Note:         v.Note,
				}
			default:
				res.Annotations[c.idx] = Annotation{
					FindingID:    f.ID,
					Tier:         TierS2a,
					Status:       StatusNeedsHuman,
					Disposition:  DispositionNeedsHuman,
					EvidenceRefs: slices.Clone(v.EvidenceRefs),
					Note:         v.Note,
				}
			}
			continue
		}

		// S2b: proof-to-KEEP.
		switch v.Status {
		case StatusConfirmed:
			res.Annotations[c.idx] = Annotation{
				FindingID:    f.ID,
				Tier:         TierS2b,
				Status:       StatusConfirmed,
				Disposition:  DispositionBlocking,
				EvidenceRefs: slices.Clone(v.EvidenceRefs),
				Note:         v.Note,
			}
		case StatusRefuted:
			// Refutation requires cited counter-evidence.
			if len(nonEmptyRefs(v.EvidenceRefs)) > 0 {
				res.Annotations[c.idx] = Annotation{
					FindingID:    f.ID,
					Tier:         TierS2b,
					Status:       StatusRefuted,
					Disposition:  DispositionAdvisory,
					EvidenceRefs: nonEmptyRefs(v.EvidenceRefs),
					Note:         v.Note,
				}
			} else {
				note := "refuted_without_evidence"
				if v.Note != "" {
					note = v.Note + "; " + note
				}
				ann := applyHolding(f, TierS2b, nil, note, false)
				res.Annotations[c.idx] = ann
			}
		case StatusNeedsHuman:
			res.Annotations[c.idx] = Annotation{
				FindingID:    f.ID,
				Tier:         TierS2b,
				Status:       StatusNeedsHuman,
				Disposition:  DispositionNeedsHuman,
				EvidenceRefs: slices.Clone(v.EvidenceRefs),
				Note:         v.Note,
			}
		case StatusUnverifiedBlocking:
			res.Annotations[c.idx] = Annotation{
				FindingID:    f.ID,
				Tier:         TierS2b,
				Status:       StatusUnverifiedBlocking,
				Disposition:  DispositionBlocking,
				EvidenceRefs: slices.Clone(v.EvidenceRefs),
				Note:         v.Note,
			}
		case StatusHolding, StatusInconclusive:
			// Inconclusive / holding is capped at MaxHolding, never downgraded
			// to medium advisory.
			res.Annotations[c.idx] = applyHolding(f, TierS2b, v.EvidenceRefs, v.Note, false)
		default:
			note := "invalid_verdict_status"
			if v.Note != "" {
				note = v.Note + "; " + note
			}
			res.Annotations[c.idx] = applyHolding(f, TierS2b, v.EvidenceRefs, note, false)
		}
	}

	// Overflow policy (#9+ under default MaxCandidates=8).
	for _, c := range overflow {
		f := findings[c.idx]
		if c.tier == TierS2a {
			res.Annotations[c.idx] = Annotation{
				FindingID:      f.ID,
				Tier:           TierS2a,
				Status:         StatusNeedsHuman,
				Disposition:    DispositionNeedsHuman,
				Note:           EventBudgetExceeded,
				BudgetExceeded: true,
			}
			continue
		}
		if normalizedSeverity(f.Severity) == "critical" {
			res.Annotations[c.idx] = Annotation{
				FindingID:      f.ID,
				Tier:           TierS2b,
				Status:         StatusUnverifiedBlocking,
				Disposition:    DispositionBlocking,
				Note:           NoteOverflowUnverified,
				BudgetExceeded: true,
			}
		} else {
			res.Annotations[c.idx] = applyHolding(f, TierS2b, nil, NoteOverflowUnverified, true)
		}
	}

	res.Evaluated = len(toEval)
	res.HoldingCount = holdingCount
	return res
}

func normalizedSeverity(sev string) string {
	return strings.ToLower(strings.TrimSpace(sev))
}

func severityRank(sev string) int {
	switch normalizedSeverity(sev) {
	case "critical":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 3
	case "info":
		return 4
	default:
		return 5
	}
}

func nonEmptyRefs(refs []string) []string {
	var out []string
	for _, r := range refs {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
