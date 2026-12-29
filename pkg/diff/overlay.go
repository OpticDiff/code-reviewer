package diff

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// MaxReadBytes is the hard streaming cap for ReadFile responses (32 KiB).
const MaxReadBytes = 32 * 1024

// maxBaseApplyBytes bounds base file reads while validating and applying hunks.
const maxBaseApplyBytes = 10 * 1024 * 1024

// Sentinel errors returned by OverlayCodebaseReader.
var (
	ErrPatchApplyFailed = errors.New("patch apply failed")
	ErrPathTraversal    = errors.New("path escapes repository root")
	ErrSymlinkRejected  = errors.New("symlink path rejected")
	ErrFileDeleted      = errors.New("file deleted in overlay")
	ErrNotFound         = errors.New("file not found")
)

// PatchApplyError reports a strict hunk validation failure while building an
// overlay. It unwraps to ErrPatchApplyFailed.
type PatchApplyError struct {
	Path   string
	Hunk   int
	Line   int
	Reason string
	Err    error
}

func (e *PatchApplyError) Error() string {
	return fmt.Sprintf("%s: %s (hunk %d, line %d): %s", e.Err, e.Path, e.Hunk, e.Line, e.Reason)
}

func (e *PatchApplyError) Unwrap() error {
	return e.Err
}

// FileInfo describes a file or directory entry returned by CodebaseReader.
type FileInfo struct {
	Path  string
	IsDir bool
	Size  int64
	Mode  string // e.g. "100644", "100755", "120000"
}

// SearchMatch describes a single line match returned by SearchCode.
type SearchMatch struct {
	Path string
	Line int
	Text string
}

// CodebaseReader abstracts read-only access to a repository snapshot.
type CodebaseReader interface {
	ReadFile(ctx context.Context, path string) (io.ReadCloser, error)
	SearchCode(ctx context.Context, query string, maxMatches int) ([]SearchMatch, error)
	Stat(ctx context.Context, path string) (FileInfo, error)
	List(ctx context.Context, dir string) ([]FileInfo, error)
}

// OverlayCodebaseReader wraps an immutable base CodebaseReader and serves a
// virtual post-patch view without mutating the base reader.
type OverlayCodebaseReader struct {
	base     CodebaseReader
	files    map[string]string
	fileList []string // sorted keys of files for deterministic iteration
	deleted  map[string]bool
	symlinks map[string]bool
	modes    map[string]string
}

// NewOverlayCodebaseReader validates paths, rejects symlinks (mode 120000) and
// traversal sequences, resolves renames atomically (including chains A->B->C
// and swaps A<->B) against the immutable base reader, and strictly validates
// every hunk context line.
func NewOverlayCodebaseReader(ctx context.Context, base CodebaseReader, diffs []FileDiff) (*OverlayCodebaseReader, error) {
	if base == nil {
		return nil, errors.New("base CodebaseReader must not be nil")
	}

	ov := &OverlayCodebaseReader{
		base:     base,
		files:    make(map[string]string),
		deleted:  make(map[string]bool),
		symlinks: make(map[string]bool),
		modes:    make(map[string]string),
	}

	type preparedDiff struct {
		diff    FileDiff
		oldPath string
		newPath string
	}

	prepared := make([]preparedDiff, 0, len(diffs))
	destinations := make(map[string]bool, len(diffs))

	// Pass 1: canonicalize paths, reject traversals and 120000 symlinks, and
	// record all destination paths so swaps (A<->B) never delete a newly
	// assigned target.
	for i := range diffs {
		d := diffs[i]
		var oldP, newP string
		var err error
		if d.OldPath != "" {
			oldP, err = CanonicalizeVirtualPath(d.OldPath)
			if err != nil {
				return nil, err
			}
		}
		if d.NewPath != "" {
			newP, err = CanonicalizeVirtualPath(d.NewPath)
			if err != nil {
				return nil, err
			}
		}
		if d.IsSymlink || d.OldMode == "120000" || d.NewMode == "120000" {
			if oldP != "" {
				ov.symlinks[oldP] = true
			}
			if newP != "" {
				ov.symlinks[newP] = true
			}
			return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, firstNonEmpty(newP, oldP))
		}
		if newP != "" && !d.IsDelete {
			destinations[newP] = true
		}
		prepared = append(prepared, preparedDiff{diff: d, oldPath: oldP, newPath: newP})
	}

	// Pass 2: check base reader for symlink entries and compute patched file
	// contents against the immutable base (with chain fallback only when an
	// intermediate rename source does not exist in base).
	intermediates := make(map[string]string)
	inBase := make(map[string]bool)
	chainSources := make(map[string]bool)
	for _, pd := range prepared {
		d := pd.diff
		if d.IsBinary {
			if d.IsDelete && pd.oldPath != "" && !destinations[pd.oldPath] {
				ov.deleted[pd.oldPath] = true
			}
			if d.IsRename && pd.oldPath != "" && pd.oldPath != pd.newPath && !destinations[pd.oldPath] {
				ov.deleted[pd.oldPath] = true
			}
			continue
		}

		// Delete-only entry.
		if d.IsDelete || pd.newPath == "" {
			if pd.oldPath != "" && !destinations[pd.oldPath] {
				ov.deleted[pd.oldPath] = true
			}
			continue
		}

		// Determine source path for applying hunks.
		srcPath := pd.newPath
		if d.IsRename || d.IsCopy {
			srcPath = pd.oldPath
		}

		var baseContent string
		var hasTrailingNL bool
		isNewContent := d.IsNew && !d.IsRename && !d.IsCopy

		if !isNewContent {
			if srcPath == "" {
				return nil, &PatchApplyError{
					Path:   pd.newPath,
					Hunk:   0,
					Line:   0,
					Reason: "missing source path for non-new file",
					Err:    ErrPatchApplyFailed,
				}
			}

			// First always try the immutable base reader so atomic swaps
			// (A<->B) and cycles never read mutated overlay state.
			info, statErr := base.Stat(ctx, srcPath)
			if statErr == nil {
				if info.Mode == "120000" {
					ov.symlinks[srcPath] = true
					return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, srcPath)
				}
				inBase[srcPath] = true
				content, err := readAllBounded(ctx, base, srcPath, maxBaseApplyBytes)
				if err != nil {
					return nil, err
				}
				baseContent = content
				hasTrailingNL = strings.HasSuffix(content, "\n")
			} else if errors.Is(statErr, ErrNotFound) {
				// Rename chain (A->B followed by B->C): if B was produced
				// earlier in this patch and does not exist in base, chain from it.
				if chained, ok := intermediates[srcPath]; ok && d.IsRename {
					chainSources[srcPath] = true
					baseContent = chained
					hasTrailingNL = strings.HasSuffix(chained, "\n")
				} else {
					return nil, &PatchApplyError{
						Path:   srcPath,
						Hunk:   0,
						Line:   0,
						Reason: "base file not found",
						Err:    ErrPatchApplyFailed,
					}
				}
			} else {
				return nil, statErr
			}
		}

		var finalContent string
		if len(d.Hunks) == 0 {
			finalContent = baseContent
		} else {
			var err error
			finalContent, err = applyHunks(pd.newPath, baseContent, hasTrailingNL, d.Hunks)
			if err != nil {
				return nil, err
			}
		}

		ov.files[pd.newPath] = finalContent
		intermediates[pd.newPath] = finalContent
		if d.NewMode != "" {
			ov.modes[pd.newPath] = d.NewMode
		}

		// Mark rename source deleted unless it is itself a destination of
		// another entry (e.g. swap A<->B).
		if d.IsRename && pd.oldPath != "" && pd.oldPath != pd.newPath && !destinations[pd.oldPath] {
			ov.deleted[pd.oldPath] = true
		}
	}

	// Remove purely virtual intermediate files from rename chains (A->B->C)
	// that did not exist in base, without disturbing atomic swaps (A<->B).
	for p := range chainSources {
		if !inBase[p] {
			delete(ov.files, p)
			delete(ov.modes, p)
			ov.deleted[p] = true
		}
	}

	// Build sorted fileList for deterministic iteration.
	ov.fileList = make([]string, 0, len(ov.files))
	for p := range ov.files {
		ov.fileList = append(ov.fileList, p)
	}
	slices.Sort(ov.fileList)

	return ov, nil
}

// CanonicalizeVirtualPath normalizes a repository-relative path purely in
// virtual POSIX space without calling filepath.EvalSymlinks. It rejects empty
// paths, NUL bytes, absolute paths, Windows drive letters, and any ".."
// traversal segments.
func CanonicalizeVirtualPath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrPathTraversal)
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%w: null byte in path", ErrPathTraversal)
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") {
		return "", fmt.Errorf("%w: %s", ErrPathTraversal, raw)
	}
	if len(raw) >= 2 && isASCIIAlpha(raw[0]) && raw[1] == ':' {
		return "", fmt.Errorf("%w: %s", ErrPathTraversal, raw)
	}

	slash := strings.ReplaceAll(raw, "\\", "/")
	parts := strings.Split(slash, "/")
	for _, seg := range parts {
		if seg == ".." {
			return "", fmt.Errorf("%w: %s", ErrPathTraversal, raw)
		}
	}

	cleaned := path.Clean(slash)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: %s", ErrPathTraversal, raw)
	}
	return cleaned, nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// ReadFile returns a streaming io.ReadCloser capped at MaxReadBytes (32 KiB).
func (ov *OverlayCodebaseReader) ReadFile(ctx context.Context, rawPath string) (io.ReadCloser, error) {
	p, err := CanonicalizeVirtualPath(rawPath)
	if err != nil {
		return nil, err
	}
	if ov.symlinks[p] {
		return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, p)
	}
	if content, ok := ov.files[p]; ok {
		return &limitedReadCloser{
			r:      io.LimitReader(strings.NewReader(content), MaxReadBytes),
			closer: io.NopCloser(nil),
		}, nil
	}
	if ov.deleted[p] {
		return nil, fmt.Errorf("%w: %s", ErrFileDeleted, p)
	}

	info, err := ov.base.Stat(ctx, p)
	if err != nil {
		return nil, err
	}
	if info.Mode == "120000" {
		return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, p)
	}

	rc, err := ov.base.ReadFile(ctx, p)
	if err != nil {
		return nil, err
	}
	return &limitedReadCloser{
		r:      io.LimitReader(rc, MaxReadBytes),
		closer: rc,
	}, nil
}

// Stat returns metadata for the virtual post-patch path.
func (ov *OverlayCodebaseReader) Stat(ctx context.Context, rawPath string) (FileInfo, error) {
	p, err := CanonicalizeVirtualPath(rawPath)
	if err != nil {
		return FileInfo{}, err
	}
	if ov.symlinks[p] {
		return FileInfo{}, fmt.Errorf("%w: %s", ErrSymlinkRejected, p)
	}
	if content, ok := ov.files[p]; ok {
		mode := ov.modes[p]
		if mode == "" {
			mode = "100644"
		}
		return FileInfo{
			Path:  p,
			IsDir: false,
			Size:  int64(len(content)),
			Mode:  mode,
		}, nil
	}
	if ov.deleted[p] {
		return FileInfo{}, fmt.Errorf("%w: %s", ErrFileDeleted, p)
	}
	info, err := ov.base.Stat(ctx, p)
	if err != nil {
		return FileInfo{}, err
	}
	if info.Mode == "120000" {
		return FileInfo{}, fmt.Errorf("%w: %s", ErrSymlinkRejected, p)
	}
	return info, nil
}

// List returns directory entries reflecting overlaid additions and deletions.
func (ov *OverlayCodebaseReader) List(ctx context.Context, rawDir string) ([]FileInfo, error) {
	dir := "."
	if rawDir != "" && rawDir != "." {
		var err error
		dir, err = CanonicalizeVirtualPath(rawDir)
		if err != nil {
			return nil, err
		}
	}

	entriesByPath := make(map[string]FileInfo)
	baseEntries, err := ov.base.List(ctx, dir)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	for _, e := range baseEntries {
		cp, cErr := CanonicalizeVirtualPath(e.Path)
		if cErr != nil || e.Mode == "120000" || ov.symlinks[cp] || ov.deleted[cp] {
			continue
		}
		e.Path = cp
		entriesByPath[cp] = e
	}

	for _, p := range ov.fileList {
		parent := path.Dir(p)
		if parent != dir {
			continue
		}
		mode := ov.modes[p]
		if mode == "" {
			mode = "100644"
		}
		entriesByPath[p] = FileInfo{
			Path:  p,
			IsDir: false,
			Size:  int64(len(ov.files[p])),
			Mode:  mode,
		}
	}

	keys := make([]string, 0, len(entriesByPath))
	for k := range entriesByPath {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	out := make([]FileInfo, 0, len(keys))
	for _, k := range keys {
		out = append(out, entriesByPath[k])
	}
	return out, nil
}

// SearchCode searches both the base reader (excluding deleted, symlinked, and
// overlaid files) and the patched overlay files deterministically.
func (ov *OverlayCodebaseReader) SearchCode(ctx context.Context, query string, maxMatches int) ([]SearchMatch, error) {
	if query == "" {
		return nil, nil
	}

	var results []SearchMatch

	// Search overlaid files first in sorted path order.
	for _, p := range ov.fileList {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		lines := strings.Split(ov.files[p], "\n")
		for idx, line := range lines {
			if strings.Contains(line, query) {
				results = append(results, SearchMatch{
					Path: p,
					Line: idx + 1,
					Text: line,
				})
				if maxMatches > 0 && len(results) >= maxMatches {
					return results, nil
				}
			}
		}
	}

	remaining := 0
	if maxMatches > 0 {
		remaining = maxMatches - len(results)
	}
	baseMatches, err := ov.base.SearchCode(ctx, query, 0)
	if err != nil {
		return nil, err
	}
	for _, m := range baseMatches {
		cp, cErr := CanonicalizeVirtualPath(m.Path)
		if cErr != nil {
			continue
		}
		if ov.deleted[cp] || ov.symlinks[cp] {
			continue
		}
		if _, replaced := ov.files[cp]; replaced {
			continue
		}
		m.Path = cp
		results = append(results, m)
		if maxMatches > 0 {
			remaining--
			if remaining <= 0 {
				break
			}
		}
	}

	return results, nil
}

type limitedReadCloser struct {
	r      io.Reader
	closer io.Closer
}

func (l *limitedReadCloser) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l *limitedReadCloser) Close() error               { return l.closer.Close() }

func readAllBounded(ctx context.Context, base CodebaseReader, p string, limit int64) (string, error) {
	rc, err := base.ReadFile(ctx, p)
	if err != nil {
		return "", err
	}
	defer rc.Close() //nolint:errcheck

	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit {
		return "", &PatchApplyError{
			Path:   p,
			Reason: fmt.Sprintf("base file exceeds %d bytes", limit),
			Err:    ErrPatchApplyFailed,
		}
	}
	return string(data), nil
}

func splitLinesPreserveEmpty(content string) []string {
	if content == "" {
		return nil
	}
	content = strings.TrimSuffix(content, "\n")
	return strings.Split(content, "\n")
}

func applyHunks(filePath, baseContent string, baseHasTrailingNL bool, hunks []Hunk) (string, error) {
	baseLines := splitLinesPreserveEmpty(baseContent)
	out := make([]string, 0, len(baseLines))
	cursor := 0
	trailingNL := baseHasTrailingNL

	for hi := range hunks {
		h := &hunks[hi]

		// New-file hunk (OldStart == 0, OldCount == 0).
		if h.OldStart == 0 && h.OldCount == 0 {
			trailingNL = true
			for li := range h.Lines {
				l := &h.Lines[li]
				if l.Type != LineAdded {
					return "", &PatchApplyError{
						Path:   filePath,
						Hunk:   hi,
						Line:   li + 1,
						Reason: "new-file hunk contains non-added line",
						Err:    ErrPatchApplyFailed,
					}
				}
				out = append(out, l.Content)
				trailingNL = !l.NoNewline
			}
			continue
		}

		startIdx := h.OldStart - 1
		if startIdx < cursor || startIdx > len(baseLines) {
			return "", &PatchApplyError{
				Path:   filePath,
				Hunk:   hi,
				Line:   h.OldStart,
				Reason: fmt.Sprintf("hunk start out of range (have %d lines, cursor at %d)", len(baseLines), cursor+1),
				Err:    ErrPatchApplyFailed,
			}
		}

		out = append(out, baseLines[cursor:startIdx]...)
		cursor = startIdx

		for li := range h.Lines {
			l := &h.Lines[li]
			switch l.Type {
			case LineContext:
				if cursor >= len(baseLines) {
					return "", &PatchApplyError{
						Path:   filePath,
						Hunk:   hi,
						Line:   cursor + 1,
						Reason: fmt.Sprintf("context past EOF: want %q", l.Content),
						Err:    ErrPatchApplyFailed,
					}
				}
				if baseLines[cursor] != l.Content {
					return "", &PatchApplyError{
						Path:   filePath,
						Hunk:   hi,
						Line:   cursor + 1,
						Reason: fmt.Sprintf("context mismatch: got %q, want %q", baseLines[cursor], l.Content),
						Err:    ErrPatchApplyFailed,
					}
				}
				out = append(out, l.Content)
				trailingNL = !l.NoNewline
				cursor++
			case LineRemoved:
				if cursor >= len(baseLines) {
					return "", &PatchApplyError{
						Path:   filePath,
						Hunk:   hi,
						Line:   cursor + 1,
						Reason: fmt.Sprintf("removed line past EOF: want %q", l.Content),
						Err:    ErrPatchApplyFailed,
					}
				}
				if baseLines[cursor] != l.Content {
					return "", &PatchApplyError{
						Path:   filePath,
						Hunk:   hi,
						Line:   cursor + 1,
						Reason: fmt.Sprintf("removed line mismatch: got %q, want %q", baseLines[cursor], l.Content),
						Err:    ErrPatchApplyFailed,
					}
				}
				cursor++
			case LineAdded:
				out = append(out, l.Content)
				trailingNL = !l.NoNewline
			}
		}
	}

	if cursor < len(baseLines) {
		out = append(out, baseLines[cursor:]...)
		trailingNL = baseHasTrailingNL
	}

	if len(out) == 0 {
		return "", nil
	}
	res := strings.Join(out, "\n")
	if trailingNL {
		res += "\n"
	}
	return res, nil
}
