package reviewer

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/OpticDiff/code-reviewer/v2/internal/diff"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
)

// ValidateFindings checks that each finding references a valid line in the diff.
// Invalid findings are dropped and logged. Returns the filtered set.
func ValidateFindings(findings []model.Finding, diffs []diff.FileDiff) []model.Finding {
	// Build a lookup: file -> set of valid new line numbers.
	validLines := make(map[string]map[int]bool)
	parsedDiff := &ParsedDiff{
		FileDiffs: make(map[string]*diff.FileDiff),
		FullFiles: nil, // We don't have full files here currently.
	}
	for i := range diffs {
		d := &diffs[i]
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		parsedDiff.FileDiffs[path] = d

		lines := make(map[int]bool)
		for _, h := range d.Hunks {
			for _, l := range h.Lines {
				if l.Type == diff.LineAdded && l.NewLineNo > 0 {
					lines[l.NewLineNo] = true
				}
			}
		}
		validLines[path] = lines
	}

	var valid []model.Finding
	dropped := 0

	for _, f := range findings {
		fileLines, fileExists := validLines[f.File]
		if !fileExists {
			// Try partial path match (model might return different path format).
			matched := false
			for path, lines := range validLines {
				if pathMatch(f.File, path) {
					fileLines = lines
					f.File = path // Normalize to the actual path.
					matched = true
					break
				}
			}
			if !matched {
				// Fall back to ResolvePosition before dropping
				if pos := ResolvePosition(parsedDiff, f); pos != nil {
					f.File = pos.File
					reanchor(&f, pos.Line)
					valid = append(valid, f)
					continue
				}

				slog.Warn("dropping finding: file not in diff",
					"file", f.File,
					"title", f.Title,
				)
				dropped++
				continue
			}
		}

		if f.OldLine > 0 {
			if !fileLines[f.Line] && isRemovedLine(f.File, f.OldLine, diffs) {
				// The finding is about deleted code: anchor it on the old side only.
				f.Line = 0
				f.EndLine = 0
				f.Suggestion = "" // Suggestions replace new-file lines; a removed line has none.
				valid = append(valid, f)
				continue
			}
			f.OldLine = 0 // Not a removed line: fall back to the new-side checks.
		}

		if f.Line <= 0 || !fileLines[f.Line] {
			// Line not in the changed set. Check if it's at least in the file's hunks.
			if f.Line > 0 && isInHunkRange(f.File, f.Line, diffs) {
				// Line is in a hunk but not a changed line — still useful as a note.
				valid = append(valid, f)
				continue
			}

			// Fall back to ResolvePosition before dropping
			if pos := ResolvePosition(parsedDiff, f); pos != nil {
				f.File = pos.File
				reanchor(&f, pos.Line)
				valid = append(valid, f)
				continue
			}

			slog.Warn("dropping finding: invalid line number",
				"file", f.File,
				"line", f.Line,
				"title", f.Title,
			)
			dropped++
			continue
		}

		valid = append(valid, f)
	}

	if dropped > 0 {
		slog.Info(fmt.Sprintf("validation: %d findings valid, %d dropped (invalid line refs)", len(valid), dropped))
	}

	valid = sanitizeSuggestions(valid)
	valid = dropMojibakeSuggestions(valid, diffs)

	return valid
}

// sanitizeSuggestions cleans up suggestion fields that contain common model
// artifacts: markdown code fences, diff markers, explanatory prefixes, and
// trailing prose. Suggestions that appear to be prose rather than code are
// cleared to prevent invalid code from being applied.
func sanitizeSuggestions(findings []model.Finding) []model.Finding {
	for i := range findings {
		s := findings[i].Suggestion
		if s == "" {
			continue
		}

		// Strip markdown code fences (```lang\n...\n```).
		s = stripCodeFences(s)

		// Strip leading/trailing whitespace.
		s = strings.TrimSpace(s)

		// Strip diff markers (lines starting with "+ " or "- ", like unified diff).
		// Only strip when the marker is followed by a space to avoid corrupting
		// valid code like negative numbers (-1), increment (++i), or pointers (*-).
		lines := strings.Split(s, "\n")
		var cleaned []string
		allMarkers := true
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if (strings.HasPrefix(trimmed, "+ ") || strings.HasPrefix(trimmed, "- ")) && len(trimmed) > 2 {
				// Strip the single marker prefix and space, keep the code.
				cleaned = append(cleaned, trimmed[2:])
			} else if trimmed == "+" || trimmed == "-" {
				// Empty diff line — skip.
				cleaned = append(cleaned, "")
			} else {
				allMarkers = false
				cleaned = append(cleaned, line)
			}
		}
		if allMarkers && len(cleaned) > 0 {
			s = strings.Join(cleaned, "\n")
		}

		// Strip common explanatory prefixes.
		for _, prefix := range []string{"Fix:", "fix:", "Suggestion:", "suggestion:", "Corrected:", "corrected:"} {
			s = strings.TrimPrefix(s, prefix)
		}
		s = strings.TrimSpace(s)

		// Drop suggestions that look like prose rather than code.
		// Heuristic: if the suggestion is a single line with no code-like
		// characters and reads like a sentence, clear it.
		if !strings.Contains(s, "\n") && looksLikeProse(s) {
			slog.Debug("clearing prose-like suggestion",
				"file", findings[i].File,
				"title", findings[i].Title,
				"suggestion", s,
			)
			s = ""
		}

		findings[i].Suggestion = s
	}
	return findings
}

// dropMojibakeSuggestions clears suggestions that re-emit the source lines
// they replace with UTF-8 bytes decoded as Latin-1 (e.g. "ï¬\u0080" for "ﬀ").
// Applying such a suggestion would corrupt the file, so the finding is kept
// and only the suggestion is dropped.
func dropMojibakeSuggestions(findings []model.Finding, diffs []diff.FileDiff) []model.Finding {
	for i := range findings {
		f := &findings[i]
		if f.Suggestion == "" {
			continue
		}
		source := sourceLines(diffs, f.File, f.Line, f.EndLine)
		if hasMojibakeOf(f.Suggestion, source) {
			slog.Warn("dropping suggestion: non-ASCII text does not match the source line",
				"file", f.File,
				"line", f.Line,
				"title", f.Title,
			)
			f.Suggestion = ""
		}
	}
	return findings
}

// sourceLines returns the new-side text of lines [line, endLine] of file as
// present in the diff (added and context lines).
func sourceLines(diffs []diff.FileDiff, file string, line, endLine int) string {
	if endLine < line {
		endLine = line
	}
	var sb strings.Builder
	for _, d := range diffs {
		if d.NewPath != file && (d.NewPath != "" || d.OldPath != file) {
			continue
		}
		for _, h := range d.Hunks {
			for _, l := range h.Lines {
				if l.Type != diff.LineRemoved && l.NewLineNo >= line && l.NewLineNo <= endLine {
					sb.WriteString(l.Content)
					sb.WriteByte('\n')
				}
			}
		}
	}
	return sb.String()
}

// hasMojibakeOf reports whether s contains a run of Latin-1-range characters
// (U+0080-U+00FF) whose bytes form valid UTF-8 that appears in source, i.e.
// source text that was decoded one byte per character.
func hasMojibakeOf(s, source string) bool {
	var run []byte
	flush := func() bool {
		defer func() { run = run[:0] }()
		return len(run) > 0 && utf8.Valid(run) && strings.Contains(source, string(run))
	}
	for _, r := range s {
		if r >= 0x80 && r <= 0xFF {
			run = append(run, byte(r))
			continue
		}
		if flush() {
			return true
		}
	}
	return flush()
}

// stripCodeFences removes markdown code fences from a string.
func stripCodeFences(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) < 2 {
		return s
	}
	first := strings.TrimSpace(lines[0])
	last := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(first, "```") && last == "```" {
		return strings.Join(lines[1:len(lines)-1], "\n")
	}
	return s
}

// looksLikeProse returns true if the string appears to be natural language
// rather than code. Uses simple heuristics.
func looksLikeProse(s string) bool {
	if len(s) < 10 {
		return false
	}
	// Code typically has: =, (, ), {, }, ;, :, [, ], <, >
	codeChars := 0
	for _, c := range s {
		switch c {
		case '=', '(', ')', '{', '}', ';', '[', ']', '<', '>':
			codeChars++
		}
	}
	if codeChars > 0 {
		return false
	}
	// Starts with capital, ends with period → likely prose.
	// But exclude method calls like "Server.Close()" — those have parens (already caught above).
	if len(s) > 0 && s[0] >= 'A' && s[0] <= 'Z' && s[len(s)-1] == '.' {
		return true
	}
	// Require at least 2 prose indicator words to reduce false positives
	// on code that happens to contain a common English word.
	proseWords := []string{" the ", " should ", " instead ", " use ", " consider ", " rather ", " make sure ", " with ", " from ", " into "}
	matches := 0
	lower := strings.ToLower(s)
	for _, w := range proseWords {
		if strings.Contains(lower, w) {
			matches++
		}
	}
	return matches >= 2
}

// pathMatch checks if two file paths refer to the same file,
// handling cases where one might be a suffix of the other.
func pathMatch(a, b string) bool {
	if a == b {
		return true
	}
	// Handle "a/foo/bar.go" vs "foo/bar.go".
	if len(a) > len(b) && len(a) > len(b)+1 {
		return a[len(a)-len(b)-1:] == "/"+b
	}
	if len(b) > len(a) && len(b) > len(a)+1 {
		return b[len(b)-len(a)-1:] == "/"+a
	}
	return false
}

// isInHunkRange checks if a line number falls within any hunk of the given file.
func isInHunkRange(file string, line int, diffs []diff.FileDiff) bool {
	for _, d := range diffs {
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		if path != file {
			continue
		}
		for _, h := range d.Hunks {
			end := h.NewStart + h.NewCount
			if line >= h.NewStart && line < end {
				return true
			}
		}
	}
	return false
}

// isRemovedLine reports whether oldLine is the pre-change number of a line the
// diff removes from the given file.
func isRemovedLine(file string, oldLine int, diffs []diff.FileDiff) bool {
	for _, d := range diffs {
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		if path != file {
			continue
		}
		for _, h := range d.Hunks {
			for _, l := range h.Lines {
				if l.Type == diff.LineRemoved && l.OldLineNo == oldLine {
					return true
				}
			}
		}
	}
	return false
}
