package reviewer

import (
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/OpticDiff/code-reviewer/v2/internal/diff"
	"github.com/OpticDiff/code-reviewer/v2/internal/config"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
	"github.com/OpticDiff/code-reviewer/v2/internal/vcs"
)

// AuditEntry is a single structured log record written after each review run.
type AuditEntry struct {
	Timestamp      time.Time          `json:"timestamp"`
	DurationMs     int64              `json:"duration_ms"`
	Version        string             `json:"version"`
	Mode           string             `json:"mode"`
	Profile        string             `json:"profile,omitempty"`
	Model          string             `json:"model"`
	PlatformVisibility string         `json:"platform_visibility,omitempty"`
	ProjectID      string             `json:"project_id,omitempty"`
	MRID           string             `json:"mr_id,omitempty"`
	FilesReviewed  []string           `json:"files_reviewed"`
	FilesSkipped   []string           `json:"files_skipped,omitempty"`
	FilesSkippedDetail []SkippedFile `json:"files_skipped_detail,omitempty"`
	FindingsCount  int                `json:"findings_count"`
	ProfileFilteredCount int          `json:"profile_filtered_count,omitempty"`
	DedupedCount   int                `json:"deduped_count,omitempty"`
	SuggestionsDropped int            `json:"suggestions_dropped,omitempty"`
	CacheHits      int                `json:"cache_hits,omitempty"`
	SeverityCounts map[string]int     `json:"severity_counts"`
	Usage          *model.TokenUsage  `json:"usage,omitempty"`
	Incremental    bool               `json:"incremental,omitempty"`
	PlatformRuleHashes map[string]string `json:"platform_rule_hashes,omitempty"`
	PlatformRulesCount int               `json:"platform_rules_count,omitempty"`

	// Suppressed lists findings left out of this run's comments because a
	// thread with the same fingerprint was dismissed. They are not part of
	// SeverityCounts, which counts the findings that were posted.
	Suppressed               []SuppressedEntry `json:"suppressed,omitempty"`
	SuppressedSeverityCounts map[string]int    `json:"suppressed_severity_counts,omitempty"`

	// AgentVerdicts records the agent loop's outcome per examined finding.
	AgentVerdicts []FindingVerdict `json:"agent_verdicts,omitempty"`
	// Agent summarises the agent loop run; nil when the loop did not run.
	Agent *AgentAudit `json:"agent,omitempty"`
}

// SuppressedEntry records one finding that was not posted because a person
// dismissed an earlier thread for it.
type SuppressedEntry struct {
	Fingerprint     string `json:"fingerprint"`
	Severity        string `json:"severity"`
	Category        string `json:"category"`
	File            string `json:"file"`
	Line            int    `json:"line"`
	OldLine         int    `json:"old_line,omitempty"`
	RuleName        string `json:"rule_name,omitempty"`
	DismissedNoteID int    `json:"dismissed_note_id"` // First note of the dismissed thread; 0 if unknown.
	AuthorOnly      bool   `json:"author_only"`
}

// auditSuppressed describes the suppressed findings and the thread each one
// matched. Counts use the same keys as AuditEntry.SeverityCounts. Both results
// are nil when nothing was suppressed, so the audit fields are omitted.
func auditSuppressed(suppressed []model.Finding, dismissed []vcs.DismissedFinding) ([]SuppressedEntry, map[string]int) {
	if len(suppressed) == 0 {
		return nil, nil
	}
	known := strongestDismissals(dismissed)
	entries := make([]SuppressedEntry, 0, len(suppressed))
	counts := make(map[string]int)
	for _, f := range suppressed {
		d := known[f.Fingerprint]
		entries = append(entries, SuppressedEntry{
			Fingerprint:     f.Fingerprint,
			Severity:        strings.ToLower(f.Severity),
			Category:        f.Category,
			File:            f.File,
			Line:            f.Line,
			OldLine:         f.OldLine,
			RuleName:        f.RuleName,
			DismissedNoteID: d.NoteID,
			AuthorOnly:      d.AuthorOnly,
		})
		counts[f.Severity]++
	}
	return entries, counts
}

// buildAuditEntry constructs an AuditEntry from the review run data.
func buildAuditEntry(cfg *config.Config, diffs []diff.FileDiff, skippedFiles []string, findings []model.Finding, dedupedCount, cacheHits int, usage *model.TokenUsage, duration time.Duration) AuditEntry {
	files := make([]string, 0, len(diffs))
	for _, d := range diffs {
		path := d.NewPath
		if path == "" {
			path = d.OldPath
		}
		files = append(files, path)
	}

	severityCounts := make(map[string]int)
	for _, f := range findings {
		severityCounts[f.Severity]++
	}

	entry := AuditEntry{
		Timestamp:          time.Now().UTC(),
		DurationMs:         duration.Milliseconds(),
		Mode:               cfg.Mode(),
		Profile:            cfg.Profile,
		Model:              cfg.Model,
		PlatformVisibility: cfg.PlatformVisibility,
		FilesReviewed:      files,
		FilesSkipped:       skippedFiles,
		FindingsCount:      len(findings),
		DedupedCount:       dedupedCount,
		CacheHits:          cacheHits,
		SeverityCounts:     severityCounts,
		Incremental:        cfg.Incremental,
		PlatformRuleHashes: cfg.PlatformRuleFileHashes,
		PlatformRulesCount: len(cfg.PlatformRules),
	}

	if cfg.CIMode {
		entry.ProjectID = cfg.CIProjectID
		entry.MRID = cfg.CIMergeRequestID
	}

	if usage != nil && usage.TotalTokens > 0 {
		entry.Usage = usage
	}

	return entry
}

// WriteAuditLog appends a single JSON line to the audit log file.
func WriteAuditLog(path string, entry AuditEntry) (retErr error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); retErr == nil {
			retErr = closeErr
		}
	}()

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = f.Write(data)
	return err
}
