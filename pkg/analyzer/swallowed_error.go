package analyzer

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

const (
	// RuleBlankErrAssign flags blank-identifier assignment of an error variable (e.g. `_ = err`).
	RuleBlankErrAssign = "swallowed-error/blank-err-assign"
	// RuleEmptyErrCheck flags empty `if err != nil {}` blocks.
	RuleEmptyErrCheck = "swallowed-error/empty-err-check"
	// RuleBlankCallErr flags blank-identifier assignments discarding error-idiomatic call results.
	RuleBlankCallErr = "swallowed-error/blank-call-err"
)

// errorIdiomaticFuncs lists package-qualified stdlib calls whose last return
// value is an error.
var errorIdiomaticFuncs = map[string]bool{
	"os.Remove":       true,
	"os.RemoveAll":    true,
	"os.Mkdir":        true,
	"os.MkdirAll":     true,
	"os.WriteFile":    true,
	"os.Chmod":        true,
	"os.Rename":       true,
	"os.Setenv":       true,
	"os.Unsetenv":     true,
	"json.Unmarshal":  true,
	"json.Marshal":    true,
	"io.Copy":         true,
	"io.WriteString":  true,
	"fmt.Fprintf":     true,
	"fmt.Fprintln":    true,
	"fmt.Fprint":      true,
	"strconv.Atoi":    true,
	"strconv.ParseInt": true,
}

// errorIdiomaticMethods lists common Go method names whose last return value
// is conventionally an error.
var errorIdiomaticMethods = map[string]bool{
	"Close":         true,
	"Write":         true,
	"Flush":         true,
	"Sync":          true,
	"Encode":        true,
	"Decode":        true,
	"Exec":          true,
	"ExecContext":   true,
	"Rollback":      true,
	"Commit":        true,
	"Scan":          true,
	"Remove":        true,
	"MarshalJSON":   true,
	"UnmarshalJSON": true,
	"Shutdown":      true,
}

// SwallowedErrorAnalyzer detects ignored or discarded errors in Go source files
// using stdlib go/parser and go/ast only.
type SwallowedErrorAnalyzer struct{}

// Name returns the unique analyzer name.
func (SwallowedErrorAnalyzer) Name() string {
	return "swallowed-error"
}

// Analyze inspects a Go file for swallowed errors. Non-Go files are skipped.
func (a SwallowedErrorAnalyzer) Analyze(file FileInput) ([]Finding, error) {
	if !strings.HasSuffix(strings.ToLower(file.Path), ".go") {
		return nil, nil
	}

	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file.Path, file.Content, 0)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", file.Path, err)
	}

	lines := strings.Split(strings.ReplaceAll(string(file.Content), "\r\n", "\n"), "\n")
	snippetAt := func(line int) string {
		if line >= 1 && line <= len(lines) {
			return strings.TrimSpace(lines[line-1])
		}
		return ""
	}

	var findings []Finding

	ast.Inspect(parsed, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			findings = append(findings, checkAssignStmt(a.Name(), file.Path, fset, node, snippetAt)...)
		case *ast.IfStmt:
			if f, ok := checkEmptyErrIf(a.Name(), file.Path, fset, node, snippetAt); ok {
				findings = append(findings, f)
			}
		}
		return true
	})

	return findings, nil
}

func checkAssignStmt(name, filePath string, fset *token.FileSet, stmt *ast.AssignStmt, snippetAt func(int) string) []Finding {
	var findings []Finding

	// Multi-RHS assignment: `_ = err` or `_, _ = a, readErr`.
	if len(stmt.Lhs) == len(stmt.Rhs) {
		for i, lhs := range stmt.Lhs {
			if !isBlankIdent(lhs) {
				continue
			}
			rhs := stmt.Rhs[i]
			if ident, ok := rhs.(*ast.Ident); ok && isErrorVarName(ident.Name) {
				pos := fset.Position(stmt.Pos())
				findings = append(findings, Finding{
					Analyzer: name,
					RuleID:   RuleBlankErrAssign,
					File:     filePath,
					Line:     pos.Line,
					Severity: "medium",
					Category: "error-handling",
					Message:  fmt.Sprintf("error variable %q is explicitly discarded with blank identifier", ident.Name),
					Snippet:  snippetAt(pos.Line),
				})
				continue
			}
			if call, ok := rhs.(*ast.CallExpr); ok {
				if desc, match := isErrorIdiomaticCall(call); match {
					pos := fset.Position(stmt.Pos())
					findings = append(findings, Finding{
						Analyzer: name,
						RuleID:   RuleBlankCallErr,
						File:     filePath,
						Line:     pos.Line,
						Severity: "medium",
						Category: "error-handling",
						Message:  fmt.Sprintf("error return from %s is discarded with blank identifier", desc),
						Snippet:  snippetAt(pos.Line),
					})
				}
			}
		}
		return findings
	}

	// Single multi-return RHS: `val, _ := json.Marshal(x)` or `_, _ = fmt.Fprintf(...)`.
	if len(stmt.Rhs) == 1 && len(stmt.Lhs) > 1 {
		lastLHS := stmt.Lhs[len(stmt.Lhs)-1]
		if !isBlankIdent(lastLHS) {
			return nil
		}
		if call, ok := stmt.Rhs[0].(*ast.CallExpr); ok {
			if desc, match := isErrorIdiomaticCall(call); match {
				pos := fset.Position(stmt.Pos())
				findings = append(findings, Finding{
					Analyzer: name,
					RuleID:   RuleBlankCallErr,
					File:     filePath,
					Line:     pos.Line,
					Severity: "medium",
					Category: "error-handling",
					Message:  fmt.Sprintf("error return from %s is discarded with blank identifier", desc),
					Snippet:  snippetAt(pos.Line),
				})
			}
		}
	}

	return findings
}

func checkEmptyErrIf(name, filePath string, fset *token.FileSet, stmt *ast.IfStmt, snippetAt func(int) string) (Finding, bool) {
	if stmt.Body == nil || len(stmt.Body.List) > 0 {
		return Finding{}, false
	}
	bin, ok := stmt.Cond.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return Finding{}, false
	}
	errName, matched := matchErrNilCheck(bin.X, bin.Y)
	if !matched {
		return Finding{}, false
	}
	start := fset.Position(stmt.Pos())
	end := fset.Position(stmt.End())
	return Finding{
		Analyzer: name,
		RuleID:   RuleEmptyErrCheck,
		File:     filePath,
		Line:     start.Line,
		EndLine:  end.Line,
		Severity: "medium",
		Category: "error-handling",
		Message:  fmt.Sprintf("empty `if %s != nil {}` block swallows error without handling", errName),
		Snippet:  snippetAt(start.Line),
	}, true
}

func matchErrNilCheck(x, y ast.Expr) (string, bool) {
	if isNilIdent(y) {
		if id, ok := x.(*ast.Ident); ok && isErrorVarName(id.Name) {
			return id.Name, true
		}
	}
	if isNilIdent(x) {
		if id, ok := y.(*ast.Ident); ok && isErrorVarName(id.Name) {
			return id.Name, true
		}
	}
	return "", false
}

func isBlankIdent(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "_"
}

func isNilIdent(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "nil"
}

func isErrorVarName(name string) bool {
	return name == "err" ||
		strings.HasSuffix(name, "Err") ||
		strings.HasPrefix(name, "err") && len(name) > 3 && name[3] >= 'A' && name[3] <= 'Z'
}

func isErrorIdiomaticCall(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if pkg, isPkg := sel.X.(*ast.Ident); isPkg {
		qual := pkg.Name + "." + sel.Sel.Name
		if errorIdiomaticFuncs[qual] {
			return qual + "()", true
		}
	}
	if errorIdiomaticMethods[sel.Sel.Name] {
		return sel.Sel.Name + "()", true
	}
	return "", false
}
