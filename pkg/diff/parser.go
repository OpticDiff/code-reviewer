// Package diff provides hardened unified diff parsing, deterministic position
// resolution, 3-tier finding fingerprinting, and an immutable overlay codebase
// reader.
//
// This package uses only the Go standard library and avoids map iteration in
// position resolution so callers can execute it safely inside deterministic
// workflows.
package diff

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// MaxLineBytes caps the length of a single parsed diff line before it is
// skipped and the owning FileDiff is marked Incomplete.
const MaxLineBytes = 10 * 1024 * 1024

// FileDiff represents the parsed diff for a single file.
type FileDiff struct {
	OldPath    string
	NewPath    string
	OldMode    string
	NewMode    string
	Hunks      []Hunk
	IsBinary   bool
	IsNew      bool
	IsDelete   bool
	IsRename   bool
	IsCopy     bool
	IsSymlink  bool
	Incomplete bool
	SkipReason string
}

// LineCount returns the total number of added and removed lines in this diff.
func (fd *FileDiff) LineCount() int {
	count := 0
	for i := range fd.Hunks {
		for j := range fd.Hunks[i].Lines {
			t := fd.Hunks[i].Lines[j].Type
			if t == LineAdded || t == LineRemoved {
				count++
			}
		}
	}
	return count
}

// RawText returns the unified diff text for this file's hunks.
func (fd *FileDiff) RawText() string {
	var sb strings.Builder
	for i := range fd.Hunks {
		h := &fd.Hunks[i]
		sb.WriteString(h.Header)
		sb.WriteByte('\n')
		for j := range h.Lines {
			l := &h.Lines[j]
			switch l.Type {
			case LineAdded:
				sb.WriteByte('+')
			case LineRemoved:
				sb.WriteByte('-')
			case LineContext:
				sb.WriteByte(' ')
			}
			sb.WriteString(l.Content)
			sb.WriteByte('\n')
			if l.NoNewline {
				sb.WriteString(`\ No newline at end of file`)
				sb.WriteByte('\n')
			}
		}
	}
	return sb.String()
}

// Hunk represents a contiguous section of changes within a file diff.
type Hunk struct {
	Header       string
	OldStart     int
	OldCount     int
	NewStart     int
	NewCount     int
	Lines        []DiffLine
	nextOld      int
	nextNew      int
	consumedOld  int
	consumedNew  int
}

func (h *Hunk) complete() bool {
	return h.consumedOld >= h.OldCount && h.consumedNew >= h.NewCount
}

// LineType indicates whether a diff line is context, added, or removed.
type LineType int

const (
	LineContext LineType = iota
	LineAdded
	LineRemoved
)

// DiffLine is a single line within a diff hunk.
type DiffLine struct {
	Type      LineType
	Content   string
	OldLineNo int
	NewLineNo int
	NoNewline bool
}

// Parse reads unified diff output using bufio.Reader.ReadBytes('\n') so
// oversized lines never abort parsing with bufio.ErrTooLong; instead they are
// discarded cleanly and the owning FileDiff is marked Incomplete.
func Parse(r io.Reader) ([]FileDiff, error) {
	br := bufio.NewReaderSize(r, 64*1024)

	var diffs []FileDiff
	var current *FileDiff
	var sawOldHeader bool
	var sawSkippedBeforeHeader bool
	var headerSkipReason string

	flush := func() {
		if current != nil {
			diffs = append(diffs, *current)
			current = nil
			sawOldHeader = false
		}
	}

	inIncompleteHunk := func() bool {
		if current == nil || len(current.Hunks) == 0 {
			return false
		}
		return !current.Hunks[len(current.Hunks)-1].complete()
	}

	for {
		line, tooLong, eof, err := readLineBounded(br, MaxLineBytes)
		if err != nil {
			return nil, fmt.Errorf("reading diff: %w", err)
		}
		if eof && len(line) == 0 && !tooLong {
			break
		}

		if tooLong {
			if current != nil {
				current.Incomplete = true
				if current.SkipReason == "" {
					current.SkipReason = "line_too_long"
				}
			} else {
				sawSkippedBeforeHeader = true
				headerSkipReason = "line_too_long"
			}
			if eof {
				break
			}
			continue
		}

		// Strip trailing '\r' only for header/metadata lines; hunk body lines
		// preserve CRLF '\r' in Content.
		metaLine := strings.TrimSuffix(line, "\r")

		// A "diff --git " line starts a new file block.
		if !inIncompleteHunk() && strings.HasPrefix(metaLine, "diff --git ") {
			flush()
			oldPath, newPath := parseDiffGitHeader(strings.TrimPrefix(metaLine, "diff --git "))
			current = &FileDiff{
				OldPath: oldPath,
				NewPath: newPath,
			}
			if sawSkippedBeforeHeader {
				current.Incomplete = true
				current.SkipReason = headerSkipReason
				sawSkippedBeforeHeader = false
				headerSkipReason = ""
			}
			if eof {
				break
			}
			continue
		}

		// Accept headerless unified diffs beginning with "--- " when not inside
		// an active (incomplete) hunk.
		if !inIncompleteHunk() && strings.HasPrefix(metaLine, "--- ") {
			if current == nil || len(current.Hunks) > 0 || sawOldHeader {
				flush()
				current = &FileDiff{}
				if sawSkippedBeforeHeader {
					current.Incomplete = true
					current.SkipReason = headerSkipReason
					sawSkippedBeforeHeader = false
					headerSkipReason = ""
				}
			}
			sawOldHeader = true
			p, isDevNull := parseUnifiedHeaderPath(strings.TrimPrefix(metaLine, "--- "), "a/")
			if isDevNull {
				current.OldPath = ""
				current.IsNew = true
			} else {
				current.OldPath = p
			}
			if eof {
				break
			}
			continue
		}

		if current == nil {
			if eof {
				break
			}
			continue
		}

		// Inside an incomplete hunk, every line is a hunk body line (including
		// removed SQL comments starting with "--- " or added "+++ " lines) or
		// the "\ No newline at end of file" marker.
		if inIncompleteHunk() {
			if strings.HasPrefix(metaLine, "\\") {
				h := &current.Hunks[len(current.Hunks)-1]
				if len(h.Lines) > 0 {
					h.Lines[len(h.Lines)-1].NoNewline = true
				}
			} else {
				appendHunkLine(&current.Hunks[len(current.Hunks)-1], line)
			}
			if eof {
				break
			}
			continue
		}

		// Not inside an incomplete hunk: inspect metadata, headers, and hunk starts.
		switch {
		case strings.HasPrefix(metaLine, "+++ "):
			p, isDevNull := parseUnifiedHeaderPath(strings.TrimPrefix(metaLine, "+++ "), "b/")
			if isDevNull {
				current.NewPath = ""
				current.IsDelete = true
			} else {
				current.NewPath = p
			}
		case strings.HasPrefix(metaLine, "Binary files "), strings.HasPrefix(metaLine, "GIT binary patch"):
			current.IsBinary = true
		case strings.HasPrefix(metaLine, "new file mode "):
			mode := strings.TrimSpace(strings.TrimPrefix(metaLine, "new file mode "))
			current.IsNew = true
			current.NewMode = mode
			if mode == "120000" {
				current.IsSymlink = true
			}
		case strings.HasPrefix(metaLine, "deleted file mode "):
			mode := strings.TrimSpace(strings.TrimPrefix(metaLine, "deleted file mode "))
			current.IsDelete = true
			current.OldMode = mode
			if mode == "120000" {
				current.IsSymlink = true
			}
		case strings.HasPrefix(metaLine, "old mode "):
			mode := strings.TrimSpace(strings.TrimPrefix(metaLine, "old mode "))
			current.OldMode = mode
			if mode == "120000" {
				current.IsSymlink = true
			}
		case strings.HasPrefix(metaLine, "new mode "):
			mode := strings.TrimSpace(strings.TrimPrefix(metaLine, "new mode "))
			current.NewMode = mode
			if mode == "120000" {
				current.IsSymlink = true
			}
		case strings.HasPrefix(metaLine, "rename from "):
			current.IsRename = true
			current.OldPath = unquoteGitPath(strings.TrimPrefix(metaLine, "rename from "))
		case strings.HasPrefix(metaLine, "rename to "):
			current.IsRename = true
			current.NewPath = unquoteGitPath(strings.TrimPrefix(metaLine, "rename to "))
		case strings.HasPrefix(metaLine, "copy from "):
			current.IsCopy = true
			current.OldPath = unquoteGitPath(strings.TrimPrefix(metaLine, "copy from "))
		case strings.HasPrefix(metaLine, "copy to "):
			current.IsCopy = true
			current.NewPath = unquoteGitPath(strings.TrimPrefix(metaLine, "copy to "))
		case strings.HasPrefix(metaLine, "@@"):
			hunk, err := parseHunkHeader(metaLine)
			if err != nil {
				return nil, fmt.Errorf("parsing hunk header %q: %w", metaLine, err)
			}
			current.Hunks = append(current.Hunks, *hunk)
		case len(current.Hunks) > 0 && strings.HasPrefix(metaLine, "\\"):
			h := &current.Hunks[len(current.Hunks)-1]
			if len(h.Lines) > 0 {
				h.Lines[len(h.Lines)-1].NoNewline = true
			}
		default:
			// Ignore unknown metadata, index headers, binary patch payload lines,
			// or trailing blank lines without crashing or corrupting state.
		}

		if eof {
			break
		}
	}

	flush()
	return diffs, nil
}

// readLineBounded reads a single '\n'-terminated line from br, preserving any
// '\r' before '\n'. If the line exceeds maxBytes, the remainder up to '\n' (or
// EOF) is discarded and tooLong is returned as true.
func readLineBounded(br *bufio.Reader, maxBytes int) (line string, tooLong bool, eof bool, err error) {
	var buf bytes.Buffer
	for {
		chunk, readErr := br.ReadSlice('\n')
		if readErr == nil {
			if !tooLong {
				if buf.Len()+len(chunk) > maxBytes {
					tooLong = true
					buf.Reset()
				} else {
					buf.Write(chunk)
				}
			}
			break
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			if !tooLong {
				if buf.Len()+len(chunk) > maxBytes {
					tooLong = true
					buf.Reset()
				} else {
					buf.Write(chunk)
				}
			}
			continue
		}
		if errors.Is(readErr, io.EOF) {
			eof = true
			if !tooLong {
				if buf.Len()+len(chunk) > maxBytes {
					tooLong = true
					buf.Reset()
				} else {
					buf.Write(chunk)
				}
			}
			break
		}
		return "", false, false, readErr
	}

	if tooLong {
		return "", true, eof, nil
	}

	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return string(raw), false, eof, nil
}

// parseDiffGitHeader extracts old and new paths from the argument portion of a
// "diff --git <old> <new>" line, supporting C-quoted paths and " b/" inside
// unquoted paths.
func parseDiffGitHeader(rest string) (oldPath, newPath string) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", ""
	}

	// If the first path is C-quoted, decode it directly.
	if rest[0] == '"' {
		first, rem, ok := scanCQuoted(rest)
		if ok {
			oldPath = strings.TrimPrefix(first, "a/")
			rem = strings.TrimLeft(rem, " \t")
			if len(rem) > 0 {
				if rem[0] == '"' {
					if second, _, ok2 := scanCQuoted(rem); ok2 {
						newPath = strings.TrimPrefix(second, "b/")
					} else {
						newPath = strings.TrimPrefix(rem, "b/")
					}
				} else {
					newPath = strings.TrimPrefix(rem, "b/")
				}
			}
			return oldPath, newPath
		}
	}

	// Fast, exact path for unchanged unquoted files containing " b/" inside
	// the path: "a/<P> b/<P>".
	if strings.HasPrefix(rest, "a/") {
		afterA := rest[2:]
		if len(afterA) >= 3 && (len(afterA)-3)%2 == 0 {
			n := (len(afterA) - 3) / 2
			if afterA[n:n+3] == " b/" && afterA[:n] == afterA[n+3:] {
				return afterA[:n], afterA[:n]
			}
		}
	}

	// Handle unquoted old path followed by quoted new path.
	if idx := strings.Index(rest, " \""); idx >= 0 {
		left := rest[:idx]
		right := strings.TrimLeft(rest[idx+1:], " \t")
		if second, _, ok := scanCQuoted(right); ok {
			return strings.TrimPrefix(left, "a/"), strings.TrimPrefix(second, "b/")
		}
	}

	// Split from the right on " b/" so embedded " b/" in the old path stays
	// intact; authoritative "--- "/"+++ " or rename headers override later.
	if idx := strings.LastIndex(rest, " b/"); idx >= 0 {
		left := rest[:idx]
		right := rest[idx+1:]
		return strings.TrimPrefix(left, "a/"), strings.TrimPrefix(right, "b/")
	}

	// Final fallback: single space split.
	if idx := strings.IndexByte(rest, ' '); idx >= 0 {
		return strings.TrimPrefix(rest[:idx], "a/"), strings.TrimPrefix(rest[idx+1:], "b/")
	}
	return strings.TrimPrefix(rest, "a/"), ""
}

// scanCQuoted parses a leading C-quoted string token from s using
// strconv.Unquote.
func scanCQuoted(s string) (unquoted, rest string, ok bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			val, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", s, false
			}
			return val, s[i+1:], true
		}
	}
	return "", s, false
}

// unquoteGitPath decodes a C-quoted git path if wrapped in quotes; otherwise
// returns the trimmed path unchanged.
func unquoteGitPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		if u, err := strconv.Unquote(raw); err == nil {
			return u
		}
	}
	return raw
}

// parseUnifiedHeaderPath parses the path following "--- " or "+++ ",
// stripping optional tab-separated timestamps, unquoting C-quoted paths,
// honoring "/dev/null", and removing a single leading prefix ("a/" or "b/").
func parseUnifiedHeaderPath(raw, sidePrefix string) (path string, isDevNull bool) {
	if tab := strings.IndexByte(raw, '\t'); tab >= 0 {
		raw = raw[:tab]
	}
	raw = unquoteGitPath(raw)
	if raw == "/dev/null" {
		return "", true
	}
	return strings.TrimPrefix(raw, sidePrefix), false
}

// parseHunkHeader parses "@@ -old[,count] +new[,count] @@ optional context".
func parseHunkHeader(line string) (*Hunk, error) {
	h := &Hunk{Header: line}

	rest := strings.TrimPrefix(line, "@@")
	if len(rest) < 2 {
		return nil, fmt.Errorf("malformed hunk header")
	}
	idx := strings.Index(rest[1:], "@@")
	if idx < 0 {
		return nil, fmt.Errorf("malformed hunk header")
	}
	ranges := strings.TrimSpace(rest[:idx+1])

	parts := strings.Fields(ranges)
	if len(parts) < 2 {
		return nil, fmt.Errorf("expected 2 range specs, got %d", len(parts))
	}
	if !strings.HasPrefix(parts[0], "-") || !strings.HasPrefix(parts[1], "+") {
		return nil, fmt.Errorf("malformed range prefixes in %q", ranges)
	}

	oldRange := strings.TrimPrefix(parts[0], "-")
	newRange := strings.TrimPrefix(parts[1], "+")

	var err error
	h.OldStart, h.OldCount, err = parseRange(oldRange)
	if err != nil {
		return nil, fmt.Errorf("old range: %w", err)
	}
	h.NewStart, h.NewCount, err = parseRange(newRange)
	if err != nil {
		return nil, fmt.Errorf("new range: %w", err)
	}
	h.nextOld = h.OldStart
	h.nextNew = h.NewStart

	return h, nil
}

func parseRange(s string) (start, count int, err error) {
	parts := strings.SplitN(s, ",", 2)
	start, err = strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, err
	}
	if start < 0 {
		return 0, 0, fmt.Errorf("negative start %d", start)
	}
	if len(parts) == 2 {
		count, err = strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, err
		}
		if count < 0 {
			return 0, 0, fmt.Errorf("negative count %d", count)
		}
	} else {
		count = 1
	}
	return start, count, nil
}

func appendHunkLine(h *Hunk, line string) {
	dl := parseDiffLine(line, h)
	h.Lines = append(h.Lines, dl)
	switch dl.Type {
	case LineContext:
		h.nextOld++
		h.nextNew++
		h.consumedOld++
		h.consumedNew++
	case LineAdded:
		h.nextNew++
		h.consumedNew++
	case LineRemoved:
		h.nextOld++
		h.consumedOld++
	}
}

func parseDiffLine(line string, h *Hunk) DiffLine {
	dl := DiffLine{}
	if len(line) == 0 {
		dl.Type = LineContext
		dl.OldLineNo = h.nextOld
		dl.NewLineNo = h.nextNew
		return dl
	}

	switch line[0] {
	case '+':
		dl.Type = LineAdded
		dl.Content = line[1:]
		dl.NewLineNo = h.nextNew
	case '-':
		dl.Type = LineRemoved
		dl.Content = line[1:]
		dl.OldLineNo = h.nextOld
	default:
		dl.Type = LineContext
		if line[0] == ' ' {
			dl.Content = line[1:]
		} else {
			dl.Content = line
		}
		dl.OldLineNo = h.nextOld
		dl.NewLineNo = h.nextNew
	}
	return dl
}
