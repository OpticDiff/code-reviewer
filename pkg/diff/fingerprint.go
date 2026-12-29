package diff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path"
	"slices"
	"strings"
)

// FindingFingerprint captures a 3-tier fingerprint for tracking review
// findings across incremental diff revisions.
type FindingFingerprint struct {
	AnchorHash       string   `json:"anchor_hash"`
	StatementASTHash string   `json:"statement_ast_hash,omitempty"`
	SymbolKey        string   `json:"symbol_key"`
	EvidenceFiles    []string `json:"evidence_files,omitempty"`
}

// FingerprintInput provides the data required to compute a FindingFingerprint.
type FingerprintInput struct {
	Path          string
	Rule          string
	Category      string
	Line          int      // 1-indexed target line
	Lines         []string // optional file lines (Line N is Lines[N-1])
	Source        []byte   // optional Go source for StatementASTHash & symbol extraction
	Symbol        string   // optional enclosing symbol name override
	EvidenceFiles []string // optional cross-file evidence paths
}

// ComputeFingerprint produces a 3-tier FindingFingerprint:
//  1. AnchorHash: SHA256[:16] hex of path + rule/category + trimmed line ±1 context.
//  2. StatementASTHash: optional SHA256[:16] hex of the smallest covering Go AST
//     statement node (never an enclosing FuncDecl).
//  3. SymbolKey: canonical path + rule/category + enclosing symbol name.
func ComputeFingerprint(in FingerprintInput) FindingFingerprint {
	cleanPath := cleanSlashPath(in.Path)
	ruleOrCat := strings.ToLower(strings.TrimSpace(in.Rule))
	if ruleOrCat == "" {
		ruleOrCat = strings.ToLower(strings.TrimSpace(in.Category))
	}

	lines := in.Lines
	if len(lines) == 0 && len(in.Source) > 0 {
		lines = strings.Split(strings.ReplaceAll(string(in.Source), "\r\n", "\n"), "\n")
	}

	prevLine, currLine, nextLine := contextWindow(lines, in.Line)
	anchorHash := sha256Hex16(strings.Join([]string{
		cleanPath,
		ruleOrCat,
		prevLine,
		currLine,
		nextLine,
	}, "\x00"))

	var stmtHash string
	enclosingSymbol := strings.TrimSpace(in.Symbol)
	if len(in.Source) > 0 && in.Line > 0 && strings.HasSuffix(strings.ToLower(cleanPath), ".go") {
		h, sym := computeGoStatementHash(cleanPath, ruleOrCat, in.Source, in.Line)
		stmtHash = h
		if enclosingSymbol == "" {
			enclosingSymbol = sym
		}
	}

	symbolKey := cleanPath + ":" + ruleOrCat
	if enclosingSymbol != "" {
		symbolKey += ":" + enclosingSymbol
	}

	return FindingFingerprint{
		AnchorHash:       anchorHash,
		StatementASTHash: stmtHash,
		SymbolKey:        symbolKey,
		EvidenceFiles:    normalizeEvidenceFiles(in.EvidenceFiles),
	}
}

func computeGoStatementHash(filePath, ruleOrCat string, src []byte, targetLine int) (stmtHash, enclosingSymbol string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, src, 0)
	if err != nil {
		return "", ""
	}

	var bestStmt ast.Stmt
	bestSpan := -1
	var funcBody *ast.BlockStmt

	// Track enclosing declaration symbol covering targetLine.
	for _, decl := range file.Decls {
		dStart := fset.Position(decl.Pos()).Line
		dEnd := fset.Position(decl.End()).Line
		if targetLine < dStart || targetLine > dEnd {
			continue
		}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			enclosingSymbol = formatFuncSymbol(d)
			funcBody = d.Body
		case *ast.GenDecl:
			enclosingSymbol = formatGenDeclSymbol(fset, d, targetLine)
		}
	}

	// Find the smallest covering ast.Stmt, explicitly excluding any
	// FuncDecl (not an ast.Stmt) and the function's top-level BlockStmt.
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		startLine := fset.Position(n.Pos()).Line
		endLine := fset.Position(n.End()).Line
		if targetLine < startLine || targetLine > endLine {
			return false
		}
		stmt, ok := n.(ast.Stmt)
		if !ok {
			return true
		}
		if blk, isBlock := stmt.(*ast.BlockStmt); isBlock && blk == funcBody {
			return true
		}
		// Prefer non-block statements over surrounding block statements when
		// both cover the target line.
		span := int(n.End() - n.Pos())
		if bestStmt == nil {
			bestStmt = stmt
			bestSpan = span
			return true
		}
		_, bestIsBlock := bestStmt.(*ast.BlockStmt)
		_, curIsBlock := stmt.(*ast.BlockStmt)
		if (bestIsBlock && !curIsBlock) || (bestIsBlock == curIsBlock && span < bestSpan) {
			bestStmt = stmt
			bestSpan = span
		}
		return true
	})

	if bestStmt == nil {
		return "", enclosingSymbol
	}

	// Never emit a hash for a standalone BlockStmt (e.g., an empty block on a
	// brace line) if it directly wraps a whole function body; it is already
	// skipped above.
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&buf, fset, bestStmt); err != nil {
		return "", enclosingSymbol
	}
	normalized := strings.TrimSpace(buf.String())
	if normalized == "" {
		return "", enclosingSymbol
	}

	return sha256Hex16(strings.Join([]string{
		filePath,
		ruleOrCat,
		normalized,
	}, "\x00")), enclosingSymbol
}

func formatFuncSymbol(d *ast.FuncDecl) string {
	if d.Name == nil {
		return ""
	}
	if d.Recv != nil && len(d.Recv.List) > 0 {
		recv := formatExprName(d.Recv.List[0].Type)
		if recv != "" {
			return recv + "." + d.Name.Name
		}
	}
	return d.Name.Name
}

func formatExprName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return formatExprName(e.X)
	case *ast.IndexExpr:
		return formatExprName(e.X)
	case *ast.IndexListExpr:
		return formatExprName(e.X)
	default:
		return ""
	}
}

func formatGenDeclSymbol(fset *token.FileSet, d *ast.GenDecl, targetLine int) string {
	for _, spec := range d.Specs {
		if targetLine < fset.Position(spec.Pos()).Line || targetLine > fset.Position(spec.End()).Line {
			continue
		}
		switch s := spec.(type) {
		case *ast.TypeSpec:
			if s.Name != nil {
				return s.Name.Name
			}
		case *ast.ValueSpec:
			if len(s.Names) > 0 && s.Names[0] != nil {
				return s.Names[0].Name
			}
		}
	}
	return ""
}

func contextWindow(lines []string, line int) (prev, curr, next string) {
	if line <= 0 || len(lines) == 0 {
		return "", "", ""
	}
	idx := line - 1
	if idx-1 >= 0 && idx-1 < len(lines) {
		prev = strings.TrimSpace(lines[idx-1])
	}
	if idx >= 0 && idx < len(lines) {
		curr = strings.TrimSpace(lines[idx])
	}
	if idx+1 >= 0 && idx+1 < len(lines) {
		next = strings.TrimSpace(lines[idx+1])
	}
	return prev, curr, next
}

func sha256Hex16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func cleanSlashPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean(p)
	p = strings.TrimPrefix(p, "./")
	if p == "." {
		return ""
	}
	return p
}

func normalizeEvidenceFiles(files []string) []string {
	if len(files) == 0 {
		return nil
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		c := cleanSlashPath(f)
		if c == "" {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}
