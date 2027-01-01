package scorer

import (
	"math"
	"testing"

	"github.com/OpticDiff/code-reviewer/v2/bench/internal/dataset"
	"github.com/OpticDiff/code-reviewer/v2/bench/internal/runner"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestScoreCase(t *testing.T) {
	expected := dataset.ExpectedResult{
		Findings: []dataset.ExpectedFinding{
			{File: "main.go", Line: 10, Category: "security", Title: "SQL Injection"},
			{File: "main.go", Line: 20, Category: "security", Title: "Hardcoded Creds"},
		},
		FalsePositives: []dataset.FalsePositive{
			{File: "test.go", Line: 15, Category: "security"},
		},
	}

	actuals := []model.Finding{
		{File: "main.go", Line: 11, Category: "security", Title: "SQL Injection found"}, // match finding 1
		{File: "test.go", Line: 15, Category: "security", Title: "Test error"},          // false positive
		{File: "other.go", Line: 5, Category: "style", Title: "Bad name"},               // noise
	}

	res := runner.CaseResult{
		Case:           dataset.Case{Name: "case1", Expected: expected},
		ActualFindings: actuals,
	}

	score := ScoreCase(res)

	if score.Score.TruePositives != 1 {
		t.Errorf("Expected 1 TP, got %d", score.Score.TruePositives)
	}
	if score.Score.FalseNegatives != 1 {
		t.Errorf("Expected 1 FN, got %d", score.Score.FalseNegatives)
	}
	if score.Score.FalsePositives != 1 {
		t.Errorf("Expected 1 FP, got %d", score.Score.FalsePositives)
	}
	if score.Score.Noise != 1 {
		t.Errorf("Expected 1 Noise, got %d", score.Score.Noise)
	}
	// Precision = 1 TP / (1 TP + 1 FP + 1 Noise) = 1/3.
	if !almostEqual(score.Score.Precision, 1.0/3.0) {
		t.Errorf("Expected Precision 1/3, got %f", score.Score.Precision)
	}
	if !almostEqual(score.Score.Recall, 0.5) {
		t.Errorf("Expected Recall 0.5, got %f", score.Score.Recall)
	}
}

func TestBenchMatch_RuleIDOldLineAndTolerance(t *testing.T) {
	// RuleID match required when specified.
	expRule := dataset.ExpectedFinding{File: "a.go", Line: 10, RuleID: "sql-injection", Category: "security"}
	if !BenchMatch(expRule, model.Finding{File: "a.go", Line: 13, RuleName: "SQL-INJECTION", Category: "security"}) {
		t.Errorf("expected ±3 line + case-insensitive rule_id match")
	}
	if BenchMatch(expRule, model.Finding{File: "a.go", Line: 14, RuleName: "sql-injection", Category: "security"}) {
		t.Errorf("expected diff of 4 lines NOT to match")
	}
	if BenchMatch(expRule, model.Finding{File: "a.go", Line: 10, RuleName: "other-rule", Category: "security"}) {
		t.Errorf("expected mismatched rule_id NOT to match")
	}

	// Removed-line matching via old_line.
	expOld := dataset.ExpectedFinding{File: "a.go", Line: 0, OldLine: 25, Category: "security"}
	if !BenchMatch(expOld, model.Finding{File: "a.go", Line: 0, OldLine: 28, Category: "security"}) {
		t.Errorf("expected old_line match within ±3")
	}
	if BenchMatch(expOld, model.Finding{File: "a.go", Line: 25, Category: "security"}) {
		t.Errorf("expected removed-line expected NOT to match new-side finding")
	}
}

func TestCalculateDerived_ZeroDivisionGuards(t *testing.T) {
	s := calculateDerived(Score{})
	if s.Precision != 0 || s.Recall != 0 || s.F1 != 0 {
		t.Errorf("expected zeros on empty score, got %+v", s)
	}
}
