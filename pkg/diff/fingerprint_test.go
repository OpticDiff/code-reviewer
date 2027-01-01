package diff

import (
	"testing"
)

func TestComputeFingerprint_ThreeTiersAndNoFuncDeclHash(t *testing.T) {
	src1 := `package svc

func (s *Service) Handle(err error) {
	a := 1
	_ = err
	_ = a
}
`
	// Same target statement (`_ = err`), moved down by extra lines and an
	// unrelated statement inside the same FuncDecl changed.
	src2 := `package svc

// extra comment 1
// extra comment 2

func (s *Service) Handle(err error) {
	a := 999
	_ = err
	_ = a
}
`
	// Target statement itself changed.
	src3 := `package svc

func (s *Service) Handle(err error) {
	a := 1
	log(err)
	_ = a
}
`
	fp1 := ComputeFingerprint(FingerprintInput{
		Path:          "svc/handler.go",
		Rule:          "swallowed-error/blank-err-assign",
		Line:          5,
		Source:        []byte(src1),
		EvidenceFiles: []string{"svc/helper.go", "svc/auth.go", "svc/helper.go"},
	})
	fp2 := ComputeFingerprint(FingerprintInput{
		Path:   "svc/handler.go",
		Rule:   "swallowed-error/blank-err-assign",
		Line:   8,
		Source: []byte(src2),
	})
	fp3 := ComputeFingerprint(FingerprintInput{
		Path:   "svc/handler.go",
		Rule:   "swallowed-error/blank-err-assign",
		Line:   5,
		Source: []byte(src3),
	})

	if len(fp1.AnchorHash) != 16 {
		t.Errorf("AnchorHash len = %d, want 16 (%q)", len(fp1.AnchorHash), fp1.AnchorHash)
	}
	if len(fp1.StatementASTHash) != 16 {
		t.Errorf("StatementASTHash len = %d, want 16 (%q)", len(fp1.StatementASTHash), fp1.StatementASTHash)
	}
	if fp1.SymbolKey != "svc/handler.go:swallowed-error/blank-err-assign:Service.Handle" {
		t.Errorf("SymbolKey = %q", fp1.SymbolKey)
	}
	if len(fp1.EvidenceFiles) != 2 || fp1.EvidenceFiles[0] != "svc/auth.go" || fp1.EvidenceFiles[1] != "svc/helper.go" {
		t.Errorf("EvidenceFiles = %v", fp1.EvidenceFiles)
	}
	// StatementASTHash must be invariant to line shifts and unrelated changes
	// in the enclosing FuncDecl.
	if fp1.StatementASTHash != fp2.StatementASTHash {
		t.Errorf("expected same StatementASTHash when only unrelated statement/lines changed: %q vs %q",
			fp1.StatementASTHash, fp2.StatementASTHash)
	}
	// Changing the target statement must change StatementASTHash.
	if fp1.StatementASTHash == fp3.StatementASTHash {
		t.Errorf("expected different StatementASTHash when target statement changed")
	}
}
