package diff

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type memReader struct {
	files map[string]string
	modes map[string]string
}

func (m *memReader) ReadFile(_ context.Context, p string) (io.ReadCloser, error) {
	c, ok := m.files[p]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(strings.NewReader(c)), nil
}

func (m *memReader) SearchCode(_ context.Context, query string, maxMatches int) ([]SearchMatch, error) {
	var out []SearchMatch
	for p, c := range m.files {
		for i, line := range strings.Split(c, "\n") {
			if strings.Contains(line, query) {
				out = append(out, SearchMatch{Path: p, Line: i + 1, Text: line})
				if maxMatches > 0 && len(out) >= maxMatches {
					return out, nil
				}
			}
		}
	}
	return out, nil
}

func (m *memReader) Stat(_ context.Context, p string) (FileInfo, error) {
	c, ok := m.files[p]
	if !ok {
		return FileInfo{}, ErrNotFound
	}
	mode := m.modes[p]
	if mode == "" {
		mode = "100644"
	}
	return FileInfo{Path: p, Size: int64(len(c)), Mode: mode}, nil
}

func (m *memReader) List(_ context.Context, _ string) ([]FileInfo, error) {
	var out []FileInfo
	for p, c := range m.files {
		mode := m.modes[p]
		if mode == "" {
			mode = "100644"
		}
		out = append(out, FileInfo{Path: p, Size: int64(len(c)), Mode: mode})
	}
	return out, nil
}

func readAllStr(t *testing.T, r CodebaseReader, p string) string {
	t.Helper()
	rc, err := r.ReadFile(context.Background(), p)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", p, err)
	}
	defer rc.Close() //nolint:errcheck
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%q) error: %v", p, err)
	}
	return string(b)
}

func TestOverlay_ApplyAndSearch(t *testing.T) {
	base := &memReader{
		files: map[string]string{
			"a.go": "line1\noldToken\nline3\n",
			"b.go": "keepToken\n",
		},
	}
	raw := `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,3 +1,3 @@
 line1
-oldToken
+newToken
 line3
`
	diffs, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	ov, err := NewOverlayCodebaseReader(context.Background(), base, diffs)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAllStr(t, ov, "a.go"); got != "line1\nnewToken\nline3\n" {
		t.Errorf("overlay a.go = %q", got)
	}
	// Base reader remains immutable.
	if got := readAllStr(t, base, "a.go"); got != "line1\noldToken\nline3\n" {
		t.Errorf("base mutated: %q", got)
	}
	oldMatches, err := ov.SearchCode(context.Background(), "oldToken", 10)
	if err != nil || len(oldMatches) != 0 {
		t.Errorf("expected oldToken hidden by overlay, got %v (err=%v)", oldMatches, err)
	}
	newMatches, err := ov.SearchCode(context.Background(), "newToken", 10)
	if err != nil || len(newMatches) != 1 || newMatches[0].Path != "a.go" || newMatches[0].Line != 2 {
		t.Errorf("unexpected newToken matches: %v (err=%v)", newMatches, err)
	}
}

func TestOverlay_AtomicSwapAndRenameChain(t *testing.T) {
	// Atomic swap A <-> B.
	swapBase := &memReader{
		files: map[string]string{
			"a.txt": "from-A\n",
			"b.txt": "from-B\n",
		},
	}
	swapDiff := `diff --git a/a.txt b/b.txt
rename from a.txt
rename to b.txt
diff --git a/b.txt b/a.txt
rename from b.txt
rename to a.txt
`
	diffs, err := Parse(strings.NewReader(swapDiff))
	if err != nil {
		t.Fatal(err)
	}
	ovSwap, err := NewOverlayCodebaseReader(context.Background(), swapBase, diffs)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAllStr(t, ovSwap, "a.txt"); got != "from-B\n" {
		t.Errorf("swap a.txt = %q, want from-B", got)
	}
	if got := readAllStr(t, ovSwap, "b.txt"); got != "from-A\n" {
		t.Errorf("swap b.txt = %q, want from-A", got)
	}

	// Rename chain A -> B -> C.
	chainBase := &memReader{
		files: map[string]string{
			"a.txt": "chain-content\n",
		},
	}
	chainDiff := `diff --git a/a.txt b/b.txt
rename from a.txt
rename to b.txt
diff --git a/b.txt b/c.txt
rename from b.txt
rename to c.txt
`
	cDiffs, err := Parse(strings.NewReader(chainDiff))
	if err != nil {
		t.Fatal(err)
	}
	ovChain, err := NewOverlayCodebaseReader(context.Background(), chainBase, cDiffs)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAllStr(t, ovChain, "c.txt"); got != "chain-content\n" {
		t.Errorf("chain c.txt = %q, want chain-content", got)
	}
	for _, gone := range []string{"a.txt", "b.txt"} {
		if _, err := ovChain.ReadFile(context.Background(), gone); !errors.Is(err, ErrFileDeleted) {
			t.Errorf("expected %s deleted, got err=%v", gone, err)
		}
	}
}

func TestOverlay_ContextMismatchReturnsTypedError(t *testing.T) {
	base := &memReader{
		files: map[string]string{"a.go": "actual\n"},
	}
	raw := `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,1 +1,1 @@
-wrong
+new
`
	diffs, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewOverlayCodebaseReader(context.Background(), base, diffs)
	if !errors.Is(err, ErrPatchApplyFailed) {
		t.Fatalf("expected ErrPatchApplyFailed, got %v", err)
	}
}

func TestOverlay_RejectsTraversalAndSymlinks(t *testing.T) {
	badPaths := []string{"../etc/passwd", "/etc/passwd", "a/../../b", "C:\\win\\sys"}
	for _, p := range badPaths {
		if _, err := CanonicalizeVirtualPath(p); !errors.Is(err, ErrPathTraversal) {
			t.Errorf("CanonicalizeVirtualPath(%q) = %v, want ErrPathTraversal", p, err)
		}
	}

	base := &memReader{
		files: map[string]string{"link": "target"},
		modes: map[string]string{"link": "120000"},
	}
	ov, err := NewOverlayCodebaseReader(context.Background(), base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ov.ReadFile(context.Background(), "link"); !errors.Is(err, ErrSymlinkRejected) {
		t.Errorf("expected ErrSymlinkRejected on base symlink, got %v", err)
	}

	symlinkDiff := `diff --git a/newlink b/newlink
new file mode 120000
--- /dev/null
+++ b/newlink
@@ -0,0 +1,1 @@
+target
`
	diffs, err := Parse(strings.NewReader(symlinkDiff))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewOverlayCodebaseReader(context.Background(), base, diffs); !errors.Is(err, ErrSymlinkRejected) {
		t.Errorf("expected ErrSymlinkRejected on diff symlink, got %v", err)
	}
}

func TestOverlay_ReadFileCappedAt32KiB(t *testing.T) {
	big := strings.Repeat("Z", MaxReadBytes+5000)
	base := &memReader{files: map[string]string{"big.txt": big}}
	ov, err := NewOverlayCodebaseReader(context.Background(), base, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := readAllStr(t, ov, "big.txt")
	if len(got) != MaxReadBytes {
		t.Errorf("ReadFile len = %d, want %d", len(got), MaxReadBytes)
	}
}
