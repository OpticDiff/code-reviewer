package diff

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResolvePosition_GitLabParity(t *testing.T) {
	raw := `diff --git a/pkg/old.go b/pkg/new.go
rename from pkg/old.go
rename to pkg/new.go
--- a/pkg/old.go
+++ b/pkg/new.go
@@ -10,3 +10,3 @@
 ctx line
-removed line
+added line
 end ctx
`
	diffs, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	// Added line: OldLine 0, NewLine set, OldPath preserved.
	added := ResolvePosition(diffs, "pkg/new.go", 11, SideAdded)
	if !added.Resolved {
		t.Fatalf("expected added position to resolve")
	}
	if added.OldPath != "pkg/old.go" || added.NewPath != "pkg/new.go" {
		t.Errorf("paths = (%q, %q)", added.OldPath, added.NewPath)
	}
	if added.OldLine != 0 || added.NewLine == nil || *added.NewLine != 11 {
		t.Errorf("added lines = (old=%d, new=%v)", added.OldLine, added.NewLine)
	}
	wantLC := ComputeLineCode("pkg/new.go", 0, 11)
	if added.LineCode != wantLC {
		t.Errorf("added LineCode = %q, want %q", added.LineCode, wantLC)
	}

	// Removed line: OldLine set, NewLine nil and omitted in JSON.
	removed := ResolvePosition(diffs, "pkg/new.go", 11, SideRemoved)
	if !removed.Resolved {
		t.Fatalf("expected removed position to resolve")
	}
	if removed.OldLine != 11 || removed.NewLine != nil {
		t.Errorf("removed lines = (old=%d, new=%v)", removed.OldLine, removed.NewLine)
	}
	b, err := json.Marshal(removed)
	if err != nil {
		t.Fatalf("json.Marshal error: %v", err)
	}
	if strings.Contains(string(b), `"new_line"`) {
		t.Errorf("expected new_line omitted in JSON for removed line, got %s", string(b))
	}

	// Context line: both OldLine and NewLine populated.
	ctxPos := ResolvePosition(diffs, "pkg/new.go", 10, SideContext)
	if !ctxPos.Resolved {
		t.Fatalf("expected context position to resolve")
	}
	if ctxPos.OldLine != 10 || ctxPos.NewLine == nil || *ctxPos.NewLine != 10 {
		t.Errorf("context lines = (old=%d, new=%v)", ctxPos.OldLine, ctxPos.NewLine)
	}
}

func TestResolvePosition_NewFileOldPathFallback(t *testing.T) {
	raw := `diff --git a/added.go b/added.go
new file mode 100644
--- /dev/null
+++ b/added.go
@@ -0,0 +1,1 @@
+package added
`
	diffs, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	pos := ResolvePosition(diffs, "added.go", 1, SideAdded)
	if !pos.Resolved {
		t.Fatalf("expected resolved")
	}
	if pos.OldPath != "added.go" {
		t.Errorf("OldPath = %q, want %q", pos.OldPath, "added.go")
	}
}

func TestNormalizeLine_PreservesLanguageSigils(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  -x  ", "-x"},
		{"  -- sql comment  ", "-- sql comment"},
		{"  ++i  ", "++i"},
		{"  --- divider  ", "--- divider"},
	}
	for _, tc := range cases {
		if got := normalizeLine(tc.in); got != tc.want {
			t.Errorf("normalizeLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Diff-sigil helper strips only one matching leading sigil.
	if got := normalizeDiffLine("+  ++i", LineAdded); got != "++i" {
		t.Errorf("normalizeDiffLine added = %q, want %q", got, "++i")
	}
	if got := normalizeDiffLine("--- sql comment", LineRemoved); got != "-- sql comment" {
		t.Errorf("normalizeDiffLine removed = %q, want %q", got, "-- sql comment")
	}
	if got := normalizeDiffLine(" -x", LineContext); got != "-x" {
		t.Errorf("normalizeDiffLine context = %q, want %q", got, "-x")
	}
}
