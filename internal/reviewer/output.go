package reviewer

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/OpticDiff/code-reviewer/v2/internal/config"
	"github.com/OpticDiff/code-reviewer/v2/internal/diff"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
	"github.com/OpticDiff/code-reviewer/v2/internal/vcs"
)

// TerminalOutput formats findings as colored markdown for terminal display.
func TerminalOutput(result *model.ReviewResult) string {
	var sb strings.Builder

	fmt.Fprintf(&sb, "# Review Summary\n%s\n\n", result.Summary)

	if len(result.Findings) == 0 {
		sb.WriteString("✅ No issues found. Code looks clean and ready to merge.\n")
		if result.Usage != nil && result.Usage.TotalTokens > 0 {
			fmt.Fprintf(&sb, "---\nTokens: %d in / %d out / %d total\n",
				result.Usage.InputTokens, result.Usage.OutputTokens, result.Usage.TotalTokens)
		}
		return sb.String()
	}

	fmt.Fprintf(&sb, "Found **%d** issue(s):\n\n", len(result.Findings))

	// Group by file.
	byFile := make(map[string][]model.Finding)
	var fileOrder []string
	for _, f := range result.Findings {
		if _, seen := byFile[f.File]; !seen {
			fileOrder = append(fileOrder, f.File)
		}
		byFile[f.File] = append(byFile[f.File], f)
	}

	for _, file := range fileOrder {
		fmt.Fprintf(&sb, "## File: %s\n", file)
		for _, f := range byFile[file] {
			if f.EndLine > 0 && f.EndLine > f.Line {
				fmt.Fprintf(&sb, "### L%d-%d: [%s] %s\n", f.Line, f.EndLine, f.Severity, f.Title)
			} else {
				fmt.Fprintf(&sb, "### %s: [%s] %s\n", lineLabel(f), f.Severity, f.Title)
			}
			sb.WriteString(f.Body + "\n")
			if f.Suggestion != "" {
				fmt.Fprintf(&sb, "\n```suggestion\n%s\n```\n", f.Suggestion)
			}
			sb.WriteString("\n")
		}
	}

	if result.Usage != nil && result.Usage.TotalTokens > 0 {
		fmt.Fprintf(&sb, "---\nTokens: %d in / %d out / %d total\n",
			result.Usage.InputTokens, result.Usage.OutputTokens, result.Usage.TotalTokens)
	}

	return sb.String()
}

// PostReview posts review results to a GitLab merge request or GitHub pull request.
// diffs must cover every reviewed file, including those whose findings came from the
// cache. They let inline comments carry the pre-rename path and, for unchanged lines,
// the pre-change line number, which GitLab requires alongside the new one.
// If changedFiles is non-nil, only cleans previous comments on those files (incremental mode).
func PostReview(ctx context.Context, cfg *config.Config, client vcs.NotePoster, result *model.ReviewResult, diffs []diff.FileDiff, version *vcs.DiffVersion, changedFiles []string, profile string) error {
	return postReview(ctx, cfg, client, result, diffs, version, changedFiles, profile, threadCarryOver{inline: result.Findings})
}

// threadCarryOver describes how a review relates to threads from earlier runs.
type threadCarryOver struct {
	dismissed []string        // Fingerprints of dismissed threads that cleanup must leave in place.
	open      []string        // Fingerprints of open threads whose findings this review reports again; cleanup must leave them open.
	inline    []model.Finding // Findings to post as inline comments; the summary lists all of result.Findings.
}

// postReview is PostReview plus the carry-over from earlier runs.
func postReview(ctx context.Context, cfg *config.Config, client vcs.NotePoster, result *model.ReviewResult, diffs []diff.FileDiff, version *vcs.DiffVersion, changedFiles []string, profile string, carry threadCarryOver) error {
	// When platform visibility is security-team-only, redact finding details
	// from PR comments. Full details are preserved in SARIF and audit log.
	redacted := cfg.PlatformVisibility == "security-team-only" && profile == "platform"

	req := vcs.SubmitReviewRequest{
		Summary:          formatSummaryNote(result, profile, redacted),
		Version:          version,
		CleanupMode:      string(cfg.CleanupMode),
		ChangedFiles:     changedFiles,
		KeepFingerprints: carry.dismissed,
		OpenFingerprints: carry.open,
	}

	// Suppress inline comments entirely when redacted — finding details
	// are only available via SARIF (Security tab) and the audit log.
	if !redacted && cfg.CommentMode == config.CommentModeDiscussions && version != nil {
		for _, f := range carry.inline {
			if f.Line <= 0 && f.OldLine > 0 {
				// A removed line has no new-side number and cannot take a
				// suggestion or a new-side range.
				req.Comments = append(req.Comments, vcs.ReviewComment{
					Path:    f.File,
					OldPath: oldPathFor(diffs, f.File),
					OldLine: f.OldLine,
					Body:    formatInlineComment(f),
				})
				continue
			}
			req.Comments = append(req.Comments, vcs.ReviewComment{
				Path:       f.File,
				Line:       f.Line,
				OldPath:    oldPathFor(diffs, f.File),
				OldLine:    oldLineFor(diffs, f.File, f.Line),
				EndLine:    f.EndLine,
				Body:       formatInlineComment(f),
				Suggestion: neutralizeMarkers(f.Suggestion),
			})
		}
	}

	if err := client.SubmitReview(ctx, cfg.CIProjectID, cfg.CIMergeRequestID, req); err != nil {
		return err
	}

	if cfg.UpdateDescription {
		if updater, ok := client.(vcs.DescriptionUpdater); ok {
			section := buildDescriptionSection(formatSummaryNote(result, profile, redacted), profile)
			existing, err := updater.GetDescription(ctx, cfg.CIProjectID, cfg.CIMergeRequestID)
			if err != nil {
				slog.Warn("failed to get description for update", "error", err)
			} else {
				newDesc := replaceDescriptionSection(existing, section, profile)
				if err := updater.SetDescription(ctx, cfg.CIProjectID, cfg.CIMergeRequestID, newDesc); err != nil {
					slog.Warn("failed to update description", "error", err)
				} else {
					slog.Info("updated MR/PR description with review summary")
				}
			}
		}
	}

	return nil
}

// profileHeader returns the profile-specific summary header.
func profileHeader(profile string) string {
	switch profile {
	case "platform":
		return "## 🛡️ Platform & Compliance Review"
	case "product":
		return "## 🚀 Product & Code Quality Review"
	default:
		return "## 📋 Code Review Summary"
	}
}

func formatSummaryNote(result *model.ReviewResult, profile string, redacted bool) string {
	var sb strings.Builder

	sb.WriteString(profileHeader(profile) + "\n\n")
	if redacted {
		// Use a safe fixed message — result.Summary is LLM-generated and
		// may reference specific findings, file paths, or vulnerabilities.
		sb.WriteString("Platform compliance review completed. Detailed findings are available in the SARIF report (Security tab) and audit log.\n\n")
	} else {
		sb.WriteString(result.Summary)
		sb.WriteString("\n\n")
	}

	if len(result.Findings) == 0 {
		switch profile {
		case "platform":
			sb.WriteString("✅ All platform and compliance requirements passed.\n")
		case "product":
			sb.WriteString("✅ No code quality or logic issues found.\n")
		default:
			sb.WriteString("✅ No issues found.\n")
		}
		return sb.String()
	}

	// Count by severity.
	counts := make(map[string]int)
	for _, f := range result.Findings {
		counts[f.Severity]++
	}

	sb.WriteString("### Findings\n\n")
	sb.WriteString("| Severity | Count |\n|---|---|\n")
	for _, sev := range []string{"CRITICAL", "HIGH", "MEDIUM", "LOW"} {
		if c, ok := counts[sev]; ok {
			fmt.Fprintf(&sb, "| %s %s | %d |\n", severityEmoji(sev), sev, c)
		}
	}
	sb.WriteString("\n")

	// When redacted, show only severity counts — no file paths, titles, or descriptions.
	// Full details are available in SARIF (Security tab) and the audit log.
	if redacted {
		fmt.Fprintf(&sb, "🔒 *%d finding(s) redacted from PR comments (--platform-visibility=security-team-only). See SARIF report in Security tab for full details.*\n", len(result.Findings))
		return sb.String()
	}

	// List findings.
	for _, f := range result.Findings {
		badge := ""
		if f.RuleSource == "platform" {
			badge = fmt.Sprintf(" 🛡️ **[Platform: %s]**", f.RuleName)
		} else if f.RuleName != "" {
			badge = fmt.Sprintf(" 📋 **[%s]**", f.RuleName)
		}
		fmt.Fprintf(&sb, "- %s **[%s]**%s `%s:%s` — %s\n", severityEmoji(f.Severity), f.Severity, badge, f.File, lineRef(f), f.Title)
	}

	return sb.String()
}

// neutralizeMarkers defuses HTML comment openers in model-written text so it
// cannot smuggle a fingerprint or bot marker into a comment.
func neutralizeMarkers(s string) string {
	return strings.ReplaceAll(s, "<!--", "&lt;!--")
}

func formatInlineComment(f model.Finding) string {
	f.Title = neutralizeMarkers(f.Title)
	f.Body = neutralizeMarkers(f.Body)
	f.RuleName = neutralizeMarkers(f.RuleName)
	f.RuleFile = neutralizeMarkers(f.RuleFile)
	f.RuleURL = neutralizeMarkers(f.RuleURL)
	var sb strings.Builder
	if f.RuleSource == "platform" {
		ruleBadge := f.RuleName
		if f.RuleFile != "" {
			ruleBadge = fmt.Sprintf("%s / %s", f.RuleFile, f.RuleName)
		}
		fmt.Fprintf(&sb, "%s **[%s]** 🛡️ **[Platform Policy: %s]** %s\n\n", severityEmoji(f.Severity), f.Severity, ruleBadge, f.Title)
	} else if f.RuleName != "" {
		fmt.Fprintf(&sb, "%s **[%s]** 📋 **[Rule: %s]** %s\n\n", severityEmoji(f.Severity), f.Severity, f.RuleName, f.Title)
	} else {
		fmt.Fprintf(&sb, "%s **[%s]** %s\n\n", severityEmoji(f.Severity), f.Severity, f.Title)
	}
	sb.WriteString(f.Body)
	if f.RuleURL != "" {
		fmt.Fprintf(&sb, "\n\n📖 **Documentation**: [%s](%s)", f.RuleName, f.RuleURL)
	}
	if f.Fingerprint != "" {
		sb.WriteString("\n" + vcs.FingerprintMarker(vcs.FingerprintInfo{
			Fingerprint: f.Fingerprint, Anchor: f.Anchor, AnchorLines: f.AnchorLines,
		}))
	}
	return sb.String()
}

func severityEmoji(severity string) string {
	switch strings.ToUpper(severity) {
	case "CRITICAL":
		return "🔴"
	case "HIGH":
		return "🟠"
	case "MEDIUM":
		return "🟡"
	case "LOW":
		return "🔵"
	default:
		return "⚪"
	}
}

// lineRef renders where a finding sits in its file: the new-side line number,
// or "old N" for a finding on a removed line, which has no new-side number.
func lineRef(f model.Finding) string {
	if f.Line <= 0 && f.OldLine > 0 {
		return fmt.Sprintf("old %d", f.OldLine)
	}
	return strconv.Itoa(f.Line)
}

// lineLabel is lineRef prefixed for headings: "L12", or "old L12" for a
// finding on a removed line.
func lineLabel(f model.Finding) string {
	if f.Line <= 0 && f.OldLine > 0 {
		return fmt.Sprintf("old L%d", f.OldLine)
	}
	return fmt.Sprintf("L%d", f.Line)
}
