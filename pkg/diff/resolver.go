package diff

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
)

// HunkSide identifies which side of a unified diff a line position targets.
type HunkSide int

const (
	SideAdded HunkSide = iota
	SideRemoved
	SideContext
)

// String returns the canonical string name of the HunkSide.
func (s HunkSide) String() string {
	switch s {
	case SideAdded:
		return "added"
	case SideRemoved:
		return "removed"
	case SideContext:
		return "context"
	default:
		return "unknown"
	}
}

// ResolvedPosition represents a GitLab-compatible diff anchor position.
// OldPath is always populated via firstNonEmpty(oldPath, newPath).
// NewLine is nil (omitted in JSON) for removed lines.
type ResolvedPosition struct {
	OldPath  string   `json:"old_path"`
	NewPath  string   `json:"new_path"`
	OldLine  int      `json:"old_line,omitempty"`
	NewLine  *int     `json:"new_line,omitempty"`
	LineCode string   `json:"line_code,omitempty"`
	Side     HunkSide `json:"side"`
	Resolved bool     `json:"resolved"`
}

// ComputeLineCode returns the GitLab-compatible line_code identifier:
// <sha1(path)>_<old>_<new>.
func ComputeLineCode(path string, oldLine, newLine int) string {
	sum := sha1.Sum([]byte(path))
	return fmt.Sprintf("%s_%d_%d", hex.EncodeToString(sum[:]), oldLine, newLine)
}

// ResolvePosition locates (path, line, side) inside diffs using strictly
// slice-based iteration (zero map iteration anywhere in its call graph, so it
// is deterministic and workflowcheck-safe).
func ResolvePosition(diffs []FileDiff, path string, line int, side HunkSide) ResolvedPosition {
	d := findFileDiff(diffs, path)
	if d == nil || line <= 0 {
		return ResolvedPosition{
			OldPath:  path,
			NewPath:  path,
			Side:     side,
			Resolved: false,
		}
	}

	oldPath := firstNonEmpty(d.OldPath, d.NewPath)
	newPath := firstNonEmpty(d.NewPath, d.OldPath)
	lcPath := firstNonEmpty(d.NewPath, d.OldPath)

	switch side {
	case SideRemoved:
		if l := findLine(d, LineRemoved, line, true); l != nil {
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  l.OldLineNo,
				NewLine:  nil,
				LineCode: ComputeLineCode(lcPath, l.OldLineNo, 0),
				Side:     SideRemoved,
				Resolved: true,
			}
		}
		if l := findLine(d, LineContext, line, true); l != nil {
			newLine := l.NewLineNo
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  l.OldLineNo,
				NewLine:  &newLine,
				LineCode: ComputeLineCode(lcPath, l.OldLineNo, l.NewLineNo),
				Side:     SideContext,
				Resolved: true,
			}
		}
	case SideContext:
		if l := findLine(d, LineContext, line, false); l != nil {
			newLine := l.NewLineNo
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  l.OldLineNo,
				NewLine:  &newLine,
				LineCode: ComputeLineCode(lcPath, l.OldLineNo, l.NewLineNo),
				Side:     SideContext,
				Resolved: true,
			}
		}
		if l := findLine(d, LineContext, line, true); l != nil {
			newLine := l.NewLineNo
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  l.OldLineNo,
				NewLine:  &newLine,
				LineCode: ComputeLineCode(lcPath, l.OldLineNo, l.NewLineNo),
				Side:     SideContext,
				Resolved: true,
			}
		}
	default: // SideAdded
		if l := findLine(d, LineAdded, line, false); l != nil {
			newLine := l.NewLineNo
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  0,
				NewLine:  &newLine,
				LineCode: ComputeLineCode(lcPath, 0, l.NewLineNo),
				Side:     SideAdded,
				Resolved: true,
			}
		}
		if l := findLine(d, LineContext, line, false); l != nil {
			newLine := l.NewLineNo
			return ResolvedPosition{
				OldPath:  oldPath,
				NewPath:  newPath,
				OldLine:  l.OldLineNo,
				NewLine:  &newLine,
				LineCode: ComputeLineCode(lcPath, l.OldLineNo, l.NewLineNo),
				Side:     SideContext,
				Resolved: true,
			}
		}
	}

	return ResolvedPosition{
		OldPath:  oldPath,
		NewPath:  newPath,
		Side:     side,
		Resolved: false,
	}
}

func findFileDiff(diffs []FileDiff, path string) *FileDiff {
	var byOld *FileDiff
	for i := range diffs {
		d := &diffs[i]
		if d.NewPath == path {
			return d
		}
		if byOld == nil && d.OldPath == path {
			byOld = d
		}
	}
	return byOld
}

func findLine(d *FileDiff, lineType LineType, target int, matchOld bool) *DiffLine {
	for i := range d.Hunks {
		lines := d.Hunks[i].Lines
		for j := range lines {
			l := &lines[j]
			if l.Type != lineType {
				continue
			}
			if matchOld {
				if l.OldLineNo == target {
					return l
				}
			} else if l.NewLineNo == target {
				return l
			}
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// normalizeLine trims surrounding whitespace while preserving real leading
// language syntax such as unary "-x", SQL comments "-- comment", or "++i".
func normalizeLine(s string) string {
	return strings.TrimSpace(s)
}

// normalizeDiffLine strips at most a single leading unified-diff sigil
// matching the known line type ('+' for LineAdded, '-' for LineRemoved,
// ' ' for LineContext) and then trims surrounding whitespace. It never calls
// TrimLeft(s, "+-"), so real "-x", "-- comment", and "++i" stay intact.
func normalizeDiffLine(s string, lt LineType) string {
	if len(s) > 0 {
		switch lt {
		case LineAdded:
			if s[0] == '+' {
				s = s[1:]
			}
		case LineRemoved:
			if s[0] == '-' {
				s = s[1:]
			}
		case LineContext:
			if s[0] == ' ' {
				s = s[1:]
			}
		}
	}
	return normalizeLine(s)
}
