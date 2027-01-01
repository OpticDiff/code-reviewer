package diff

import (
	"bytes"
	"strings"
	"testing"
)

func TestParse_HeaderlessDiff(t *testing.T) {
	input := `--- a/alpha.go
+++ b/alpha.go
@@ -1,2 +1,3 @@
 package alpha
+// added
 func A() {}
--- /dev/null
+++ b/beta.go
@@ -0,0 +1,2 @@
+package beta
+func B() {}
`
	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(diffs))
	}
	if diffs[0].OldPath != "alpha.go" || diffs[0].NewPath != "alpha.go" {
		t.Errorf("diffs[0] paths = (%q, %q), want (alpha.go, alpha.go)", diffs[0].OldPath, diffs[0].NewPath)
	}
	if !diffs[1].IsNew || diffs[1].OldPath != "" || diffs[1].NewPath != "beta.go" {
		t.Errorf("diffs[1] = %+v, want new file beta.go", diffs[1])
	}
}

func TestParse_HeaderlessSQLCommentRemoval(t *testing.T) {
	input := `--- a/query.sql
+++ b/query.sql
@@ -1,2 +1,1 @@
--- old comment
 SELECT 1;
`
	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expected 1 diff, got %d", len(diffs))
	}
	h := diffs[0].Hunks[0]
	if len(h.Lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(h.Lines))
	}
	if h.Lines[0].Type != LineRemoved || h.Lines[0].Content != "-- old comment" {
		t.Errorf("line 0 = (%v, %q), want (LineRemoved, %q)", h.Lines[0].Type, h.Lines[0].Content, "-- old comment")
	}
}

func TestParse_BareAtAtNoPanic(t *testing.T) {
	inputs := []string{
		"diff --git a/a.go b/a.go\n@@\n",
		"diff --git a/a.go b/a.go\n@@ \n",
		"diff --git a/a.go b/a.go\n@@@\n",
		"diff --git a/a.go b/a.go\n@@ -1,1\n",
		"diff --git a/a.go b/a.go\n@@ -1,1 +1,1\n",
		"diff --git a/a.go b/a.go\n@@ +1,1 -1,1 @@\n",
		"diff --git a/a.go b/a.go\n@@ --1,1 +1,1 @@\n",
	}
	for _, in := range inputs {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("expected error for malformed hunk header in %q, got nil", in)
		}
	}
}

func TestParse_EmbeddedBSlashAndCQuotedPaths(t *testing.T) {
	input := `diff --git a/dir b/file.go b/dir b/file.go
index 1111111..2222222 100644
@@ -1,1 +1,1 @@
-old
+new
diff --git "a/docs/caf\303\251 notes.md" "b/docs/caf\303\251 notes.md"
index 1111111..2222222 100644
--- "a/docs/caf\303\251 notes.md"
+++ "b/docs/caf\303\251 notes.md"
@@ -1,1 +1,1 @@
-hi
+hello
`
	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(diffs))
	}
	if diffs[0].OldPath != "dir b/file.go" || diffs[0].NewPath != "dir b/file.go" {
		t.Errorf("diffs[0] paths = (%q, %q), want %q", diffs[0].OldPath, diffs[0].NewPath, "dir b/file.go")
	}
	wantUTF8 := "docs/café notes.md"
	if diffs[1].OldPath != wantUTF8 || diffs[1].NewPath != wantUTF8 {
		t.Errorf("diffs[1] paths = (%q, %q), want %q", diffs[1].OldPath, diffs[1].NewPath, wantUTF8)
	}
}

func TestParse_DevNullOverridesDiffGit(t *testing.T) {
	input := `diff --git a/new.go b/new.go
--- /dev/null
+++ b/new.go
@@ -0,0 +1,1 @@
+package p
diff --git a/gone.go b/gone.go
--- a/gone.go
+++ /dev/null
@@ -1,1 +0,0 @@
-package p
`
	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(diffs))
	}
	if !diffs[0].IsNew || diffs[0].OldPath != "" || diffs[0].NewPath != "new.go" {
		t.Errorf("new file = %+v", diffs[0])
	}
	if !diffs[1].IsDelete || diffs[1].OldPath != "gone.go" || diffs[1].NewPath != "" {
		t.Errorf("deleted file = %+v", diffs[1])
	}
}

func TestParse_ModesBinaryRenameCopy(t *testing.T) {
	input := `diff --git a/script.sh b/script.sh
old mode 100644
new mode 100755
diff --git a/link b/link
new file mode 120000
--- /dev/null
+++ b/link
@@ -0,0 +1,1 @@
+target.txt
diff --git a/img.bin b/img.bin
GIT binary patch
literal 4
Mc${NkU}
diff --git a/old.go b/new.go
rename from old.go
rename to new.go
diff --git a/orig.go b/dup.go
copy from orig.go
copy to dup.go
unknown header line should be ignored
`
	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 5 {
		t.Fatalf("expected 5 diffs, got %d", len(diffs))
	}
	if diffs[0].OldMode != "100644" || diffs[0].NewMode != "100755" || diffs[0].IsSymlink {
		t.Errorf("mode diff = %+v", diffs[0])
	}
	if !diffs[1].IsSymlink || diffs[1].NewMode != "120000" {
		t.Errorf("symlink diff = %+v", diffs[1])
	}
	if !diffs[2].IsBinary {
		t.Errorf("binary diff expected IsBinary=true: %+v", diffs[2])
	}
	if !diffs[3].IsRename || diffs[3].OldPath != "old.go" || diffs[3].NewPath != "new.go" {
		t.Errorf("rename diff = %+v", diffs[3])
	}
	if !diffs[4].IsCopy || diffs[4].OldPath != "orig.go" || diffs[4].NewPath != "dup.go" {
		t.Errorf("copy diff = %+v", diffs[4])
	}
}

func TestParse_NoNewlineAndCRLF(t *testing.T) {
	input := "diff --git a/win.txt b/win.txt\r\n" +
		"--- a/win.txt\r\n" +
		"+++ b/win.txt\r\n" +
		"@@ -1,1 +1,1 @@\r\n" +
		"-old\r\n" +
		"\\ No newline at end of file\r\n" +
		"+new\r\n" +
		"\\ No newline at end of file\r\n"

	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 1 || len(diffs[0].Hunks) != 1 {
		t.Fatalf("unexpected diff structure: %+v", diffs)
	}
	lines := diffs[0].Hunks[0].Lines
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	if lines[0].Content != "old\r" || !lines[0].NoNewline {
		t.Errorf("line 0 = %+v, want Content='old\\r' NoNewline=true", lines[0])
	}
	if lines[1].Content != "new\r" || !lines[1].NoNewline {
		t.Errorf("line 1 = %+v, want Content='new\\r' NoNewline=true", lines[1])
	}
}

func TestParse_OversizedLineMarksIncomplete(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("diff --git a/big.txt b/big.txt\n")
	buf.WriteString("--- a/big.txt\n")
	buf.WriteString("+++ b/big.txt\n")
	buf.WriteString("@@ -1,1 +1,1 @@\n")
	buf.WriteByte('+')
	buf.Write(bytes.Repeat([]byte("x"), MaxLineBytes+128))
	buf.WriteByte('\n')
	buf.WriteString("diff --git a/after.go b/after.go\n")
	buf.WriteString("--- a/after.go\n")
	buf.WriteString("+++ b/after.go\n")
	buf.WriteString("@@ -1,1 +1,1 @@\n")
	buf.WriteString("-a\n+b\n")

	diffs, err := Parse(&buf)
	if err != nil {
		t.Fatalf("Parse() error on oversized line: %v", err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(diffs))
	}
	if !diffs[0].Incomplete {
		t.Errorf("expected big.txt to be marked Incomplete")
	}
	if diffs[1].NewPath != "after.go" || diffs[1].Incomplete {
		t.Errorf("expected clean after.go after oversized line, got %+v", diffs[1])
	}
}

func TestParse_HeaderlessZeroHunkRenameFollowedByFile(t *testing.T) {
	input := "--- a/old.go\n+++ b/new.go\n\n--- a/same.go\n+++ b/same.go\n@@ -1 +1 @@\n-a\n+b\n"

	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].OldPath != "old.go" || diffs[0].NewPath != "new.go" || len(diffs[0].Hunks) != 0 {
		t.Errorf("diffs[0] = %+v, want (old.go -> new.go, 0 hunks)", diffs[0])
	}
	if diffs[1].OldPath != "same.go" || diffs[1].NewPath != "same.go" || len(diffs[1].Hunks) != 1 {
		t.Errorf("diffs[1] = %+v, want (same.go -> same.go, 1 hunk)", diffs[1])
	}
}

func TestParse_HeaderlessZeroHunkEmptyNewAndDeleteFollowedByFile(t *testing.T) {
	input := "--- /dev/null\n+++ b/empty.go\n--- a/gone.go\n+++ /dev/null\n--- a/live.go\n+++ b/live.go\n@@ -1 +1 @@\n-x\n+y\n"

	diffs, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if len(diffs) != 3 {
		t.Fatalf("expected 3 diffs, got %d: %+v", len(diffs), diffs)
	}
	if !diffs[0].IsNew || diffs[0].OldPath != "" || diffs[0].NewPath != "empty.go" || len(diffs[0].Hunks) != 0 {
		t.Errorf("diffs[0] = %+v, want new empty.go with 0 hunks", diffs[0])
	}
	if !diffs[1].IsDelete || diffs[1].OldPath != "gone.go" || diffs[1].NewPath != "" || len(diffs[1].Hunks) != 0 {
		t.Errorf("diffs[1] = %+v, want deleted gone.go with 0 hunks", diffs[1])
	}
	if diffs[2].OldPath != "live.go" || diffs[2].NewPath != "live.go" || len(diffs[2].Hunks) != 1 {
		t.Errorf("diffs[2] = %+v, want live.go with 1 hunk", diffs[2])
	}
}
