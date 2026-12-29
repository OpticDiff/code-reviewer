package analyzer

import (
	"testing"
)

func TestSwallowedErrorAnalyzer_DetectsPatterns(t *testing.T) {
	src := `package sample

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

func demo(f *os.File, err error, readErr error, b []byte) {
	_ = err
	_ = readErr
	if err != nil {
	}
	if nil != readErr {
	}
	_ = f.Close()
	_, _ = fmt.Fprintf(io.Discard, "hi")
	_, _ = json.Marshal(b)
	_ = os.Remove("x")
	// Benign cases that must NOT be flagged:
	_ = 123
	if err != nil {
		fmt.Println(err)
	}
}
`
	reg := NewRegistry(SwallowedErrorAnalyzer{})
	findings, err := reg.RunAll([]FileInput{
		{Path: "sample.go", Content: []byte(src)},
		{Path: "notes.md", Content: []byte("# ignore me")},
	})
	if err != nil {
		t.Fatalf("RunAll error: %v", err)
	}

	counts := map[string]int{}
	for _, f := range findings {
		counts[f.RuleID]++
	}
	if counts[RuleBlankErrAssign] != 2 {
		t.Errorf("RuleBlankErrAssign count = %d, want 2 (findings=%+v)", counts[RuleBlankErrAssign], findings)
	}
	if counts[RuleEmptyErrCheck] != 2 {
		t.Errorf("RuleEmptyErrCheck count = %d, want 2 (findings=%+v)", counts[RuleEmptyErrCheck], findings)
	}
	if counts[RuleBlankCallErr] != 4 {
		t.Errorf("RuleBlankCallErr count = %d, want 4 (findings=%+v)", counts[RuleBlankCallErr], findings)
	}
}
