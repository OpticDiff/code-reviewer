package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/OpticDiff/code-reviewer/v2/internal/vcs"
)

// maxResponseBytes caps a single API response; var so tests can lower it.
var maxResponseBytes int64 = 10 * 1024 * 1024

const (
	apiRateDelay   = 100 * time.Millisecond
	maxRetries     = 3
	defaultRetryMs = 1000
)

// Client is an HTTP client for the GitLab REST API v4.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	retryBaseMs int // default retry delay in ms; 0 uses defaultRetryMs. Overridable for tests.
	profile     string
	botMarker   string
}

// NewClient creates a new GitLab API client.
func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/") + "/api/v4",
		token:     token,
		botMarker: "<!-- code-reviewer -->",
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// Strip auth token if redirected to a different host.
				if len(via) > 0 && req.URL.Host != via[0].URL.Host {
					req.Header.Del("PRIVATE-TOKEN")
				}
				if len(via) >= 10 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
	}
}

// SetProfile sets the profile for the bot marker.
func (c *Client) SetProfile(profile string) {
	c.profile = profile
	if profile == "" {
		c.botMarker = "<!-- code-reviewer -->"
	} else {
		c.botMarker = fmt.Sprintf("<!-- code-reviewer:%s -->", profile)
	}
}

// CompareCommits returns the list of files changed between two commits.
// Uses straight comparison (from..to) and checks for compare_timeout.
func (c *Client) CompareCommits(ctx context.Context, projectID, from, to string) ([]string, error) {
	apiURL := fmt.Sprintf("%s/projects/%s/repository/compare?from=%s&to=%s&straight=true",
		c.baseURL, url.PathEscape(projectID), url.QueryEscape(from), url.QueryEscape(to))
	var resp struct {
		CompareTimeout bool `json:"compare_timeout"`
		Diffs          []struct {
			NewPath  string `json:"new_path"`
			Collapsed bool  `json:"collapsed"`
			TooLarge  bool  `json:"too_large"`
		} `json:"diffs"`
	}
	if err := c.get(ctx, apiURL, &resp); err != nil {
		return nil, fmt.Errorf("comparing commits: %w", err)
	}
	if resp.CompareTimeout {
		return nil, fmt.Errorf("GitLab compare timed out; cannot determine changed files")
	}
	files := make([]string, 0, len(resp.Diffs))
	for _, d := range resp.Diffs {
		if d.Collapsed || d.TooLarge {
			return nil, fmt.Errorf("GitLab compare returned incomplete diffs (collapsed/too_large); cannot determine changed files")
		}
		files = append(files, d.NewPath)
	}
	return files, nil
}

// GetMRChanges fetches the merge request and its file changes.
//
// Diffs come from the paginated /diffs endpoint, since /changes is deprecated
// and silently returns empty patches for large files. Entries GitLab left out
// (collapsed or too_large) are recovered from /raw_diffs where possible;
// whatever cannot be recovered is returned with Incomplete set.
func (c *Client) GetMRChanges(ctx context.Context, projectID, mrIID string) (*vcs.MRChanges, error) {
	mrURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s", c.baseURL, url.PathEscape(projectID), mrIID)
	var mr MergeRequest
	if err := c.get(ctx, mrURL, &mr); err != nil {
		return nil, fmt.Errorf("fetching MR: %w", err)
	}

	var entries []DiffEntry
	if err := c.getPaginated(ctx, mrURL+"/diffs?per_page=100", func(raw json.RawMessage) error {
		var page []DiffEntry
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		entries = append(entries, page...)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("fetching MR diffs: %w", err)
	}

	changes := make([]vcs.DiffEntry, len(entries))
	var incomplete, suspect []int
	anyFlags := false
	for i, e := range entries {
		changes[i] = e.toVCS()
		anyFlags = anyFlags || e.hasLimitFlags()
		switch {
		case changes[i].Incomplete:
			incomplete = append(incomplete, i)
		case e.suspectEmpty():
			suspect = append(suspect, i)
		}
	}
	if len(entries) > 0 && !anyFlags {
		slog.Warn("GitLab diffs carry no collapsed/too_large flags (GitLab < 18.4); over-limit files cannot be told apart from empty ones reliably")
	}
	if anyFlags {
		suspect = nil // the flags are reliable here: an empty diff is a real one
	}
	for _, i := range suspect {
		changes[i].Incomplete = true
	}
	if len(incomplete) > 0 || len(suspect) > 0 {
		c.recoverFromRawDiffs(ctx, mrURL, changes, incomplete, suspect)
	}

	return &vcs.MRChanges{
		ID:           mr.ID,
		IID:          mr.IID,
		Title:        mr.Title,
		Description:  mr.Description,
		State:        mr.State,
		Draft:        mr.Draft,
		Changes:      changes,
		MissingFiles: missingFiles(mr, len(entries)),
	}, nil
}

// recoverFromRawDiffs fills in the patches of the incomplete entries from the
// merge request's /raw_diffs. Entries it cannot fill stay Incomplete.
//
// suspect entries are empty diffs from an instance without the collapsed and
// too_large fields. They are legitimate when raw_diffs lists the file without
// hunks (a binary file), and incomplete when raw_diffs does not list it.
func (c *Client) recoverFromRawDiffs(ctx context.Context, mrURL string, changes []vcs.DiffEntry, incomplete, suspect []int) {
	raw, _, err := c.doRaw(ctx, http.MethodGet, mrURL+"/raw_diffs")
	if err != nil {
		slog.Warn("could not fetch raw diffs for files with missing patches; leaving them unreviewed", "error", err)
		return
	}
	patches := splitRawDiff(string(raw))
	for _, i := range incomplete {
		if patch := patches[changes[i].OldPath+"\x00"+changes[i].NewPath]; patch != "" {
			changes[i].Diff = patch
			changes[i].Incomplete = false
		}
	}
	for _, i := range suspect {
		patch, listed := patches[changes[i].OldPath+"\x00"+changes[i].NewPath]
		if !listed {
			continue
		}
		changes[i].Diff = patch
		changes[i].Incomplete = false
	}
}

// splitRawDiff splits `git diff` output into per-file patches keyed by
// "oldPath\x00newPath". Each patch starts at its first hunk header, matching
// the shape of the "diff" field returned by the diffs API; files without hunks
// (binary files, pure renames) map to "". A body always ends at the next
// "diff --git " line, quoted paths included.
func splitRawDiff(raw string) map[string]string {
	patches := make(map[string]string)
	var keys []string
	var body strings.Builder
	inHunks := false
	flush := func() {
		for _, k := range keys {
			patches[k] = body.String()
		}
		keys = nil
		body.Reset()
		inHunks = false
	}
	for _, line := range strings.SplitAfter(raw, "\n") {
		if rest, ok := strings.CutPrefix(line, "diff --git "); ok {
			flush()
			for _, p := range parseGitHeaderPaths(strings.TrimSuffix(rest, "\n")) {
				keys = append(keys, p[0]+"\x00"+p[1])
			}
			continue
		}
		if !inHunks && strings.HasPrefix(line, "@@") {
			inHunks = true
		}
		if inHunks {
			body.WriteString(line)
		}
	}
	flush()
	return patches
}

// parseGitHeaderPaths returns the candidate (old, new) path pairs of a
// "diff --git" header with the prefix removed. Git quotes paths holding
// non-ASCII, quote or control characters. An unquoted pair is ambiguous when a
// path contains " b/", so every split is returned.
func parseGitHeaderPaths(rest string) [][2]string {
	if strings.HasPrefix(rest, `"`) {
		oldTok, after, ok := cutQuoted(rest)
		if !ok {
			return nil
		}
		after = strings.TrimPrefix(after, " ")
		if newTok, _, ok := cutQuoted(after); ok {
			return pairFrom(oldTok, newTok)
		}
		return pairFrom(oldTok, after)
	}
	if i := strings.Index(rest, ` "b/`); i >= 0 {
		if tok, _, ok := cutQuoted(rest[i+1:]); ok {
			return pairFrom(rest[:i], tok)
		}
	}
	var out [][2]string
	for off := 0; ; {
		i := strings.Index(rest[off:], " b/")
		if i < 0 {
			break
		}
		i += off
		out = append(out, [2]string{strings.TrimPrefix(rest[:i], "a/"), rest[i+len(" b/"):]})
		off = i + 1
	}
	return out
}

// cutQuoted unquotes the leading C-style quoted token of s.
func cutQuoted(s string) (tok, after string, ok bool) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			u, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", false
			}
			return u, s[i+1:], true
		}
	}
	return "", "", false
}

// pairFrom strips the a/ and b/ prefixes; quoted tokens are already unquoted.
func pairFrom(oldPart, newPart string) [][2]string {
	return [][2]string{{strings.TrimPrefix(oldPart, "a/"), strings.TrimPrefix(newPart, "b/")}}
}

// missingFiles returns how many files the merge request reports beyond the
// diff entries received. GitLab caps changes_count at 1000 and returns "1000+";
// that means more than 1000 files, so it counts as 1001. Empty or unparseable
// counts are not comparable and only log.
func missingFiles(mr MergeRequest, got int) int {
	count := mr.ChangesCount
	capped := strings.HasSuffix(count, "+")
	want, err := strconv.Atoi(strings.TrimSuffix(count, "+"))
	if err != nil {
		if count != "" {
			slog.Warn("merge request changes_count is not a number; cannot verify all files were received", "changes_count", count)
		}
		return 0
	}
	if capped {
		want++
	}
	if want == got {
		return 0
	}
	slog.Warn("merge request diffs do not match changes_count; some files may be missing from the review",
		"changes_count", count, "diff_entries", got)
	if want > got {
		return want - got
	}
	return 0
}

// GetMRVersions fetches the diff versions for a merge request.
// Returns versions sorted by creation time (most recent first).
func (c *Client) GetMRVersions(ctx context.Context, projectID, mrIID string) ([]vcs.DiffVersion, error) {
	url := fmt.Sprintf("%s/projects/%s/merge_requests/%s/versions", c.baseURL, url.PathEscape(projectID), mrIID)
	var versions []DiffVersion
	if err := c.get(ctx, url, &versions); err != nil {
		return nil, fmt.Errorf("fetching MR versions: %w", err)
	}
	result := make([]vcs.DiffVersion, len(versions))
	for i, v := range versions {
		result[i] = v.toVCS()
	}
	return result, nil
}

// GetDescription returns the current description of a merge request.
func (c *Client) GetDescription(ctx context.Context, projectID, mrIID string) (string, error) {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s", c.baseURL, url.PathEscape(projectID), mrIID)
	var mr struct {
		Description string `json:"description"`
	}
	if err := c.get(ctx, apiURL, &mr); err != nil {
		return "", fmt.Errorf("getting MR description: %w", err)
	}
	return mr.Description, nil
}

// SetDescription updates the description of a merge request.
func (c *Client) SetDescription(ctx context.Context, projectID, mrIID, description string) error {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s", c.baseURL, url.PathEscape(projectID), mrIID)
	type descReq struct {
		Description string `json:"description"`
	}
	return c.put(ctx, apiURL, descReq{Description: description}, nil)
}

// ApproveReview approves a merge request via the GitLab API.
// headSHA pins the approval to the reviewed revision; GitLab returns 409
// Conflict if it no longer matches the MR head.
func (c *Client) ApproveReview(ctx context.Context, projectID, mrIID, headSHA string) error {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/approve",
		c.baseURL, url.PathEscape(projectID), mrIID)
	var body interface{}
	if headSHA != "" {
		body = struct {
			SHA string `json:"sha"`
		}{SHA: headSHA}
	}
	return c.post(ctx, apiURL, body, nil)
}

const defaultSuggestionCommitMessage = "chore: apply code-reviewer suggestions"

var _ vcs.SuggestionApplier = (*Client)(nil)

type batchApplySuggestionsRequest struct {
	IDs           []int  `json:"ids"`
	CommitMessage string `json:"commit_message,omitempty"`
}

type applySuggestionRequest struct {
	CommitMessage string `json:"commit_message,omitempty"`
}

type lineSpan struct {
	from int
	to   int
}

// ApplySuggestions applies appliable inline suggestions authored by the bot on
// the merge request at headSHA. It uses PUT /suggestions/batch_apply first so
// all suggestions land in a single commit, and falls back to individual
// PUT /suggestions/:id/apply calls if the batch is rejected.
func (c *Client) ApplySuggestions(ctx context.Context, projectID, mrIID, headSHA string) (int, error) {
	if headSHA == "" {
		return 0, fmt.Errorf("applying suggestions requires a non-empty head SHA")
	}
	botUser, err := c.currentUser(ctx)
	if err != nil {
		return 0, err
	}
	discussions, err := c.ListDiscussions(ctx, projectID, mrIID)
	if err != nil {
		return 0, fmt.Errorf("listing discussions for suggestions: %w", err)
	}

	ids := appliableSuggestionIDs(discussions, c.botMarker, botUser, headSHA)
	if len(ids) == 0 {
		return 0, nil
	}

	batchReq := batchApplySuggestionsRequest{
		IDs:           ids,
		CommitMessage: defaultSuggestionCommitMessage,
	}
	batchURL := fmt.Sprintf("%s/suggestions/batch_apply", c.baseURL)
	if err := c.put(ctx, batchURL, batchReq, nil); err != nil {
		slog.Warn("batch_apply failed, falling back to individual suggestion apply",
			"count", len(ids), "error", err)
		var applied int
		var lastErr error
		singleReq := applySuggestionRequest{CommitMessage: defaultSuggestionCommitMessage}
		for _, id := range ids {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return applied, ctxErr
			}
			singleURL := fmt.Sprintf("%s/suggestions/%d/apply", c.baseURL, id)
			if applyErr := c.put(ctx, singleURL, singleReq, nil); applyErr != nil {
				slog.Warn("failed to apply suggestion individually", "suggestion_id", id, "error", applyErr)
				lastErr = applyErr
			} else {
				applied++
			}
			time.Sleep(apiRateDelay)
		}
		if applied == 0 && lastErr != nil {
			return 0, fmt.Errorf("applying suggestions: %w", lastErr)
		}
		return applied, nil
	}

	slog.Info("applied suggestions via GitLab batch_apply", "count", len(ids))
	return len(ids), nil
}

// appliableSuggestionIDs collects suggestion IDs from unresolved, unanswered
// inline discussions authored by botUser on headSHA, skipping overlapping
// line ranges within the same file.
func appliableSuggestionIDs(discussions []Discussion, botMarker, botUser, headSHA string) []int {
	if botUser == "" || headSHA == "" {
		return nil
	}
	seenSpans := make(map[string][]lineSpan)
	var ids []int
	for _, d := range discussions {
		if len(d.Notes) == 0 {
			continue
		}
		first := d.Notes[0]
		if first.System || first.Author.Username != botUser || !strings.Contains(first.Body, botMarker) {
			continue
		}
		if first.Resolved || first.Position == nil || first.Position.NewPath == "" || first.Position.HeadSHA != headSHA {
			continue
		}
		if len(threadParticipants(d, botUser)) > 0 {
			continue
		}
		file := first.Position.NewPath
		for _, s := range first.Suggestions {
			if s.ID <= 0 || !s.Appliable || s.Applied {
				continue
			}
			from, to := s.FromLine, s.ToLine
			if to < from {
				to = from
			}
			overlaps := false
			for _, sp := range seenSpans[file] {
				if from <= sp.to && to >= sp.from {
					overlaps = true
					break
				}
			}
			if overlaps {
				slog.Warn("skipping overlapping suggestion",
					"file", file, "from_line", from, "to_line", to, "suggestion_id", s.ID)
				continue
			}
			seenSpans[file] = append(seenSpans[file], lineSpan{from: from, to: to})
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// PostNote creates a simple note (comment) on a merge request.
func (c *Client) PostNote(ctx context.Context, projectID, mrIID, body string) (*vcs.Comment, error) {
	url := fmt.Sprintf("%s/projects/%s/merge_requests/%s/notes", c.baseURL, url.PathEscape(projectID), mrIID)
	req := CreateNoteRequest{Body: body + "\n" + c.botMarker}

	var note Note
	if err := c.post(ctx, url, req, &note); err != nil {
		return nil, fmt.Errorf("posting note: %w", err)
	}
	return note.toVCS(), nil
}

// CreateDiscussion creates an inline discussion (diff-anchored comment) on a merge request.
func (c *Client) CreateDiscussion(ctx context.Context, projectID, mrIID string, req vcs.InlineCommentRequest) error {
	url := fmt.Sprintf("%s/projects/%s/merge_requests/%s/discussions", c.baseURL, url.PathEscape(projectID), mrIID)

	// Convert vcs.InlineCommentRequest to GitLab-specific API request.
	glReq := CreateDiscussionRequest{
		Body: req.Body + "\n" + c.botMarker,
	}
	if req.Position != nil {
		glReq.Position = &DiscussionPosition{
			PositionType: "text",
			BaseSHA:      req.Position.BaseSHA,
			HeadSHA:      req.Position.HeadSHA,
			StartSHA:     req.Position.StartSHA,
			OldPath:      req.Position.OldPath,
			NewPath:      req.Position.NewPath,
			OldLine:      req.Position.OldLine,
			NewLine:      req.Position.NewLine,
		}
		if req.Position.EndLine != nil && req.Position.NewLine != nil {
			glReq.Position.LineRange = &DiscussionLineRange{
				Start: DiscussionLineRef{NewLine: *req.Position.NewLine, Type: "new"},
				End:   DiscussionLineRef{NewLine: *req.Position.EndLine, Type: "new"},
			}
		}
	}

	if err := c.post(ctx, url, glReq, nil); err != nil {
		return fmt.Errorf("creating discussion: %w", err)
	}
	return nil
}

// ListBotNotes returns all notes on an MR that were posted by this tool.
// Follows Link header pagination to handle MRs with >100 notes.
func (c *Client) ListBotNotes(ctx context.Context, projectID, mrIID string) ([]vcs.Comment, error) {
	initialURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/notes?per_page=100&sort=asc",
		c.baseURL, url.PathEscape(projectID), mrIID)

	var allNotes []Note
	if err := c.getPaginated(ctx, initialURL, func(raw json.RawMessage) error {
		var page []Note
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		allNotes = append(allNotes, page...)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("listing notes: %w", err)
	}

	var botNotes []vcs.Comment
	for _, n := range allNotes {
		if strings.Contains(n.Body, c.botMarker) {
			botNotes = append(botNotes, *n.toVCS())
		}
	}
	return botNotes, nil
}

type Discussion struct {
	ID    string `json:"id"`
	Notes []Note `json:"notes"`
}

// ListDiscussions returns all discussions on a merge request.
func (c *Client) ListDiscussions(ctx context.Context, projectID, mrIID string) ([]Discussion, error) {
	url := fmt.Sprintf("%s/projects/%s/merge_requests/%s/discussions", c.baseURL, url.PathEscape(projectID), mrIID)
	var discussions []Discussion
	err := c.getPaginated(ctx, url, func(page json.RawMessage) error {
		var pageDiscussions []Discussion
		if err := json.Unmarshal(page, &pageDiscussions); err != nil {
			return err
		}
		discussions = append(discussions, pageDiscussions...)
		return nil
	})
	return discussions, err
}

// ResolveDiscussion marks a discussion as resolved on a merge request.
func (c *Client) ResolveDiscussion(ctx context.Context, projectID, mrIID string, discussionID string) error {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/discussions/%s", c.baseURL, url.PathEscape(projectID), mrIID, discussionID)
	type resolveReq struct {
		Resolved bool `json:"resolved"`
	}
	return c.put(ctx, apiURL, resolveReq{Resolved: true}, nil)
}

// DeleteNote removes a note from a merge request.
func (c *Client) DeleteNote(ctx context.Context, projectID, mrIID string, noteID int) error {
	url := fmt.Sprintf("%s/projects/%s/merge_requests/%s/notes/%d", c.baseURL, url.PathEscape(projectID), mrIID, noteID)
	if err := c.delete(ctx, url); err != nil {
		return fmt.Errorf("deleting note %d: %w", noteID, err)
	}
	return nil
}

// CleanPreviousReviews deletes bot-tagged notes on an MR.
// If changedFiles is non-empty, only notes referencing those files are deleted;
// the summary note is always deleted so it can be replaced with an updated one.
func (c *Client) CleanPreviousReviews(ctx context.Context, projectID, mrIID string, changedFiles []string) (int, error) {
	return c.cleanPreviousReviews(ctx, projectID, mrIID, changedFiles, preserved{})
}

// cleanPreviousReviews is CleanPreviousReviews that leaves in place the notes
// of the threads in keep: dismissed threads, the record that lets later runs
// avoid re-raising a finding other people already closed out, and open threads
// whose finding this run reports again.
func (c *Client) cleanPreviousReviews(ctx context.Context, projectID, mrIID string, changedFiles []string, kept preserved) (int, error) {
	deleted := 0
	keep := kept.noteIDs

	if len(changedFiles) > 0 {
		changedSet := make(map[string]bool, len(changedFiles))
		for _, f := range changedFiles {
			changedSet[f] = true
		}

		discussions, err := c.ListDiscussions(ctx, projectID, mrIID)
		if err != nil {
			return 0, err
		}
		for _, d := range discussions {
			for _, n := range d.Notes {
				if strings.Contains(n.Body, c.botMarker) && n.Position != nil && changedSet[n.Position.NewPath] && !keep[n.ID] {
					if err := c.DeleteNote(ctx, projectID, mrIID, n.ID); err != nil {
						continue
					}
					deleted++
					time.Sleep(apiRateDelay)
				}
			}
		}

		notes, err := c.ListBotNotes(ctx, projectID, mrIID)
		if err != nil {
			return deleted, err
		}
		for _, n := range notes {
			// Match all profile-specific summary headers for cleanup.
			if strings.Contains(n.Body, "## 📋 Code Review Summary") ||
				strings.Contains(n.Body, "## 🛡️ Platform & Compliance Review") ||
				strings.Contains(n.Body, "## 🚀 Product & Code Quality Review") {
				if err := c.DeleteNote(ctx, projectID, mrIID, n.ID); err != nil {
					continue
				}
				deleted++
				time.Sleep(apiRateDelay)
			}
		}
		return deleted, nil
	}

	notes, err := c.ListBotNotes(ctx, projectID, mrIID)
	if err != nil {
		return 0, err
	}

	for _, n := range notes {
		if keep[n.ID] {
			continue
		}
		if err := c.DeleteNote(ctx, projectID, mrIID, n.ID); err != nil {
			// Non-fatal: may not have permission to delete all notes.
			continue
		}
		deleted++
		time.Sleep(apiRateDelay)
	}
	return deleted, nil
}

// ResolvePreviousReviews resolves all bot-tagged discussions on an MR.
func (c *Client) ResolvePreviousReviews(ctx context.Context, projectID, mrIID string, changedFiles []string) (int, error) {
	return c.resolvePreviousReviews(ctx, projectID, mrIID, changedFiles, preserved{})
}

// resolvePreviousReviews is ResolvePreviousReviews that leaves the kept
// dismissed and open discussions in keep unresolved: a person's reply or
// resolution is their state to keep, not the tool's to overwrite, and an open
// thread whose finding this run reports again must stay open.
func (c *Client) resolvePreviousReviews(ctx context.Context, projectID, mrIID string, changedFiles []string, keep preserved) (int, error) {
	discussions, err := c.ListDiscussions(ctx, projectID, mrIID)
	if err != nil {
		return 0, err
	}

	changedSet := make(map[string]bool, len(changedFiles))
	for _, f := range changedFiles {
		changedSet[f] = true
	}

	resolved := 0
	for _, d := range discussions {
		if keep.openDiscussions[d.ID] || (len(d.Notes) > 0 && keep.noteIDs[d.Notes[0].ID]) {
			continue
		}
		isBotDiscussion := false
		hasMatchingPosition := false
		isNonPositioned := true

		for _, n := range d.Notes {
			if strings.Contains(n.Body, c.botMarker) {
				isBotDiscussion = true
			}
			if n.Position != nil {
				isNonPositioned = false
				if len(changedFiles) > 0 && changedSet[n.Position.NewPath] {
					hasMatchingPosition = true
				}
			}
		}

		if isBotDiscussion {
			shouldResolve := false
			if len(changedFiles) == 0 {
				shouldResolve = true
			} else if isNonPositioned || hasMatchingPosition {
				shouldResolve = true
			}

			if shouldResolve {
				if err := c.ResolveDiscussion(ctx, projectID, mrIID, d.ID); err != nil {
					continue
				}
				resolved++
				select {
				case <-time.After(apiRateDelay):
				case <-ctx.Done():
					return resolved, ctx.Err()
				}
			}
		}
	}
	return resolved, nil
}

// SubmitReview posts a complete review to the merge request using draft notes
// for a single-notification experience. Falls back to individual discussions
// if the Draft Notes API is unavailable (GitLab < 15.11 or CE without the feature).
func (c *Client) SubmitReview(ctx context.Context, projectID, mrIID string, req vcs.SubmitReviewRequest) error {
	// 1. Clean previous bot comments.
	keep := c.preservedThreads(ctx, projectID, mrIID, req.KeepFingerprints, req.OpenFingerprints)
	if req.CleanupMode == "resolve" {
		resolved, err := c.resolvePreviousReviews(ctx, projectID, mrIID, req.ChangedFiles, keep)
		if err != nil {
			slog.Warn("failed to resolve previous reviews", "error", err)
		} else if resolved > 0 {
			slog.Info(fmt.Sprintf("resolved %d previous bot discussion(s)", resolved))
		}
	} else {
		deleted, err := c.cleanPreviousReviews(ctx, projectID, mrIID, req.ChangedFiles, keep)
		if err != nil {
			slog.Warn("failed to clean previous reviews", "error", err)
		} else if deleted > 0 {
			slog.Info(fmt.Sprintf("cleaned %d previous bot comment(s)", deleted))
		}
	}

	// 2. Try draft notes path (single notification).
	if err := c.submitViaDraftNotes(ctx, projectID, mrIID, req); err != nil {
		if !isDraftNotesUnavailable(err) {
			return err
		}

		// Draft Notes API unavailable — fall back to individual comments.
		slog.Warn("Draft Notes API unavailable, falling back to individual comments", "error", err)
		return c.submitViaIndividualComments(ctx, projectID, mrIID, req)
	}
	return nil
}

// submitViaDraftNotes creates all comments as unpublished drafts, then publishes
// them in a single batch. This produces exactly 1 notification to the MR author.
func (c *Client) submitViaDraftNotes(ctx context.Context, projectID, mrIID string, req vcs.SubmitReviewRequest) error {
	// Clean any stale unpublished drafts from a previous failed attempt.
	if err := c.deleteAllDraftNotes(ctx, projectID, mrIID); err != nil {
		// If stale drafts remain, we must not proceed — bulk_publish would republish them.
		if strings.Contains(err.Error(), "stale draft note(s) remain") {
			return fmt.Errorf("aborting draft review: %w", err)
		}
		slog.Warn("failed to clean stale draft notes", "error", err)
	}

	// Create summary draft note.
	summaryReq := CreateDraftNoteRequest{
		Note: req.Summary + "\n" + c.botMarker,
	}
	if _, err := c.createDraftNote(ctx, projectID, mrIID, summaryReq); err != nil {
		return fmt.Errorf("creating summary draft: %w", err)
	}

	// Create inline draft notes.
	var draftsFailed int
	var draftedComments []vcs.ReviewComment
	var fallbackNoteErrs error
	if req.Version != nil && len(req.Comments) > 0 {
		for _, comment := range req.Comments {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("context cancelled during draft creation: %w", err)
			}
			if comment.Path == "" || (comment.Line <= 0 && comment.OldLine <= 0) {
				slog.Warn("dropping invalid review comment",
					"path", comment.Path,
					"line", comment.Line,
				)
				continue
			}

			noteBody := comment.Body + suggestionBlock(comment)
			draftReq := CreateDraftNoteRequest{
				Note: noteBody + "\n" + c.botMarker,
				Position: &DiscussionPosition{
					PositionType: "text",
					BaseSHA:      req.Version.BaseSHA,
					HeadSHA:      req.Version.HeadSHA,
					StartSHA:     req.Version.StartSHA,
					NewPath:      comment.Path,
					OldPath:      oldPathOf(comment),
					OldLine:      oldLinePtr(comment),
					NewLine:      newLinePtr(comment),
				},
			}
			if comment.Line > 0 && comment.EndLine > comment.Line {
				draftReq.Position.LineRange = &DiscussionLineRange{
					Start: DiscussionLineRef{NewLine: comment.Line, Type: "new"},
					End:   DiscussionLineRef{NewLine: comment.EndLine, Type: "new"},
				}
			}
			if _, err := c.createDraftNote(ctx, projectID, mrIID, draftReq); err != nil {
				// Fallback: post as a regular note so feedback is not lost.
				slog.Warn("draft creation failed, posting as note fallback",
					"file", comment.Path,
					"line", comment.Line,
					"error", err,
				)
				noteBodyStr := fmt.Sprintf("**%s** — %s", commentLocation(comment), noteBody)
				if _, noteErr := c.PostNote(ctx, projectID, mrIID, noteBodyStr); noteErr != nil {
					slog.Error("note fallback also failed", "error", noteErr)
					fallbackNoteErrs = errors.Join(fallbackNoteErrs, fmt.Errorf("posting fallback note for %s: %w", commentLocation(comment), noteErr))
					draftedComments = append(draftedComments, comment)
				}
				draftsFailed++
			} else {
				draftedComments = append(draftedComments, comment)
			}
			time.Sleep(apiRateDelay) // Rate limit between draft note creations.
		}
	}

	// Publish all drafts in one batch (1 notification).
	if err := c.publishDraftNotes(ctx, projectID, mrIID); err != nil {
		// Verify whether the drafts are still unpublished before falling back to
		// individual comments, so an ambiguous error after server-side publish
		// does not duplicate the review.
		remaining, listErr := c.listDraftNotes(ctx, projectID, mrIID)
		if listErr != nil {
			return fmt.Errorf("publishing draft notes: %w (verifying unpublished drafts: %v)", err, listErr)
		}
		if len(remaining) == 0 {
			slog.Warn("draft bulk_publish returned error but no unpublished drafts remain; assuming published", "error", err)
			return fallbackNoteErrs
		}

		// GitLab rejected the batch (e.g. an invalid position only checked at
		// publish time). Delete the unpublished drafts and fall back to posting
		// the summary and remaining comments individually.
		slog.Warn("draft bulk_publish failed, cleaning up drafts and falling back to individual comments", "error", err)
		if cleanErr := c.deleteAllDraftNotes(ctx, projectID, mrIID); cleanErr != nil {
			return fmt.Errorf("publishing draft notes: %w (cleaning up unpublished drafts: %v)", err, cleanErr)
		}
		fallbackReq := req
		fallbackReq.Comments = draftedComments
		return c.submitViaIndividualComments(ctx, projectID, mrIID, fallbackReq)
	}

	if fallbackNoteErrs != nil {
		return fallbackNoteErrs
	}

	slog.Info("posted GitLab review via draft notes",
		"comments", len(req.Comments),
		"drafts_failed", draftsFailed,
	)
	return nil
}

// maxSuggestionOffset is the furthest GitLab reaches above or below a note's
// anchor line; it clamps larger offsets without error.
const maxSuggestionOffset = 100

// suggestionBlock renders the comment's suggestion as a GitLab suggestion
// fence, or "" when there is none or GitLab cannot express its range.
//
// GitLab resolves -A+B relative to the position's new_line, which this client
// sets to the comment's first line, so the block reaches down to EndLine.
func suggestionBlock(comment vcs.ReviewComment) string {
	if comment.Suggestion == "" || comment.Line <= 0 {
		return ""
	}
	below := 0
	if comment.EndLine > comment.Line {
		below = comment.EndLine - comment.Line
	}
	if below > maxSuggestionOffset {
		slog.Warn("omitting suggestion block: range exceeds GitLab's suggestion limit",
			"file", comment.Path,
			"line", comment.Line,
			"end_line", comment.EndLine,
		)
		return ""
	}
	return fmt.Sprintf("\n\n```suggestion:-0+%d\n%s\n```", below, comment.Suggestion)
}

// oldPathOf returns the path the comment's file had before the change: the
// pre-rename path for a renamed file, the file's own path otherwise.
func oldPathOf(comment vcs.ReviewComment) string {
	if comment.OldPath != "" {
		return comment.OldPath
	}
	return comment.Path
}

// newLinePtr returns the comment's new-side line number, or nil for a comment
// on a removed line, which GitLab anchors by old_line alone.
func newLinePtr(comment vcs.ReviewComment) *int {
	if comment.Line <= 0 {
		return nil
	}
	return &comment.Line
}

// commentLocation names where a comment belongs, for the merge request note
// that replaces an inline comment GitLab refused to anchor.
func commentLocation(comment vcs.ReviewComment) string {
	if comment.Line <= 0 {
		return fmt.Sprintf("%s (removed, old line %d)", comment.Path, comment.OldLine)
	}
	return fmt.Sprintf("%s:%d", comment.Path, comment.Line)
}

// oldLinePtr returns the comment's pre-change line number, or nil for an added
// line. GitLab requires both old_line and new_line to anchor a note on an
// unchanged line, and rejects the position when old_line is missing.
func oldLinePtr(comment vcs.ReviewComment) *int {
	if comment.OldLine <= 0 {
		return nil
	}
	return &comment.OldLine
}

// submitViaIndividualComments is the legacy path: PostNote + N×CreateDiscussion.
// Used as fallback when Draft Notes API is unavailable or bulk_publish fails.
func (c *Client) submitViaIndividualComments(ctx context.Context, projectID, mrIID string, req vcs.SubmitReviewRequest) error {
	// Post summary note.
	if _, err := c.PostNote(ctx, projectID, mrIID, req.Summary); err != nil {
		return fmt.Errorf("posting summary: %w", err)
	}
	slog.Info("posted review summary")

	var fallbackErrs error
	// Post inline comments if there's a diff version.
	if req.Version != nil && len(req.Comments) > 0 {
		inlinePosted := 0
		fallbackPosted := 0

		for _, comment := range req.Comments {
			if err := ctx.Err(); err != nil {
				slog.Warn("context canceled, stopping inline comment posting", "error", err)
				break
			}
			if comment.Path == "" || (comment.Line <= 0 && comment.OldLine <= 0) {
				slog.Warn("dropping invalid review comment",
					"path", comment.Path,
					"line", comment.Line,
				)
				continue
			}
			noteBody := comment.Body + suggestionBlock(comment)
			inlineReq := vcs.InlineCommentRequest{
				Body: noteBody,
				Position: &vcs.InlineCommentPosition{
					BaseSHA:  req.Version.BaseSHA,
					HeadSHA:  req.Version.HeadSHA,
					StartSHA: req.Version.StartSHA,
					NewPath:  comment.Path,
					OldPath:  oldPathOf(comment),
					OldLine:  oldLinePtr(comment),
					NewLine:  newLinePtr(comment),
				},
			}
			if comment.Line > 0 && comment.EndLine > comment.Line {
				endLine := comment.EndLine
				inlineReq.Position.EndLine = &endLine
			}

			if err := c.CreateDiscussion(ctx, projectID, mrIID, inlineReq); err != nil {
				slog.Warn("failed to create inline discussion, posting as note instead",
					"file", comment.Path,
					"line", comment.Line,
					"error", err,
				)
				// Fallback: post as a regular note.
				noteBodyStr := fmt.Sprintf("**%s** — %s", commentLocation(comment), noteBody)
				if _, err := c.PostNote(ctx, projectID, mrIID, noteBodyStr); err != nil {
					slog.Error("failed to post fallback note", "error", err)
					fallbackErrs = errors.Join(fallbackErrs, fmt.Errorf("posting fallback note for %s: %w", commentLocation(comment), err))
				} else {
					fallbackPosted++
				}
			} else {
				inlinePosted++
			}

			time.Sleep(apiRateDelay) // Rate limit.
		}
		slog.Info("posted inline comments",
			"discussions", inlinePosted,
			"fallback_notes", fallbackPosted,
			"total_findings", len(req.Comments),
		)
	}

	return fallbackErrs
}

// --- Draft Notes API methods ---

// createDraftNote creates an unpublished draft note on an MR.
func (c *Client) createDraftNote(ctx context.Context, projectID, mrIID string, req CreateDraftNoteRequest) (*DraftNote, error) {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/draft_notes",
		c.baseURL, url.PathEscape(projectID), mrIID)

	var note DraftNote
	if err := c.post(ctx, apiURL, req, &note); err != nil {
		return nil, fmt.Errorf("creating draft note: %w", err)
	}
	return &note, nil
}

// listDraftNotes returns all unpublished draft notes on an MR.
// Follows pagination to handle large numbers of stale drafts.
func (c *Client) listDraftNotes(ctx context.Context, projectID, mrIID string) ([]DraftNote, error) {
	initialURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/draft_notes?per_page=100",
		c.baseURL, url.PathEscape(projectID), mrIID)

	var allNotes []DraftNote
	if err := c.getPaginated(ctx, initialURL, func(raw json.RawMessage) error {
		var page []DraftNote
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		allNotes = append(allNotes, page...)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("listing draft notes: %w", err)
	}
	return allNotes, nil
}

// publishDraftNotes publishes all pending draft notes on an MR in a single batch.
// This results in exactly one notification to the MR author.
func (c *Client) publishDraftNotes(ctx context.Context, projectID, mrIID string) error {
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/draft_notes/bulk_publish",
		c.baseURL, url.PathEscape(projectID), mrIID)

	if err := c.post(ctx, apiURL, nil, nil); err != nil {
		return fmt.Errorf("publishing draft notes: %w", err)
	}
	return nil
}

// deleteAllDraftNotes deletes all unpublished draft notes on an MR.
// Used to clean up stale drafts from a previous failed review attempt.
// Returns an error if any drafts remain after the delete pass.
func (c *Client) deleteAllDraftNotes(ctx context.Context, projectID, mrIID string) error {
	notes, err := c.listDraftNotes(ctx, projectID, mrIID)
	if err != nil {
		return err
	}
	if len(notes) == 0 {
		return nil
	}

	var deleteFailed int
	for _, n := range notes {
		dURL := fmt.Sprintf("%s/projects/%s/merge_requests/%s/draft_notes/%d",
			c.baseURL, url.PathEscape(projectID), mrIID, n.ID)
		if err := c.delete(ctx, dURL); err != nil {
			slog.Warn("failed to delete stale draft note", "id", n.ID, "error", err)
			deleteFailed++
		}
	}

	// Verify no drafts remain — bulk_publish would republish them.
	if deleteFailed > 0 {
		remaining, err := c.listDraftNotes(ctx, projectID, mrIID)
		if err != nil {
			return fmt.Errorf("verifying draft cleanup: %w", err)
		}
		if len(remaining) > 0 {
			return fmt.Errorf("%d stale draft note(s) remain after cleanup; refusing to publish (would republish stale content)", len(remaining))
		}
	}
	return nil
}

// APIError represents an HTTP error response from the GitLab API.
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("GitLab API error %d: %s", e.StatusCode, e.Body)
}

// isDraftNotesUnavailable checks if the error indicates the Draft Notes API
// is not available (GitLab < 15.11 or the endpoint doesn't exist).
func isDraftNotesUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusNotFound
	}
	// Fallback: check message for wrapped errors that lost type info.
	msg := err.Error()
	return strings.Contains(msg, "404") && strings.Contains(msg, "Not Found")
}


// getPaginated fetches all pages of a paginated GitLab API response.
// The decode function is called with each page's raw JSON for type-safe decoding.
// Uses doRaw internally, so paginated requests get the same 429 retry handling.
func (c *Client) getPaginated(ctx context.Context, initialURL string, decode func(json.RawMessage) error) error {
	nextURL := initialURL
	for nextURL != "" {
		raw, linkHeader, err := c.doRaw(ctx, http.MethodGet, nextURL)
		if err != nil {
			return err
		}

		if err := decode(raw); err != nil {
			return fmt.Errorf("decoding response: %w", err)
		}

		// Validate the next URL stays on the same host to prevent SSRF.
		nextURL = parseLinkNext(linkHeader)
		if nextURL != "" && !c.isSameOrigin(nextURL) {
			return fmt.Errorf("pagination URL %q has a different origin than the configured GitLab host; refusing to follow (possible SSRF)", nextURL)
		}
	}
	return nil
}

// doRaw performs a GET request with 429 retry and returns the raw response body and Link header.
func (c *Client) doRaw(ctx context.Context, method, url string) ([]byte, string, error) {
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, url, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("PRIVATE-TOKEN", c.token)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("HTTP request failed: %w", err)
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			_ = resp.Body.Close()
			if attempt >= maxRetries {
				return nil, "", fmt.Errorf("GitLab API rate limited after %d retries", maxRetries)
			}
			wait := c.retryDelay(resp.Header.Get("Retry-After"))
			slog.Warn("GitLab rate limited, retrying",
				"attempt", attempt+1,
				"wait", wait,
			)
			select {
			case <-time.After(wait):
				continue
			case <-ctx.Done():
				return nil, "", ctx.Err()
			}
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()
			return nil, "", &APIError{StatusCode: resp.StatusCode, Body: string(body)}
		}

		linkHeader := resp.Header.Get("Link")
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		_ = resp.Body.Close() //nolint:errcheck
		if err != nil {
			return nil, "", fmt.Errorf("reading response: %w", err)
		}
		if int64(len(raw)) > maxResponseBytes {
			return nil, "", fmt.Errorf("response exceeds the %d byte limit", maxResponseBytes)
		}
		return raw, linkHeader, nil
	}
	return nil, "", fmt.Errorf("GitLab API rate limited after %d retries", maxRetries)
}

// isSameOrigin checks that a URL has the same scheme and host as the GitLab base URL.
func (c *Client) isSameOrigin(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return false
	}
	return parsed.Scheme == base.Scheme && parsed.Host == base.Host
}

// parseLinkNext extracts the "next" URL from a Link header.
// Format: <https://gitlab.example.com/api/v4/...?page=2>; rel="next"
func parseLinkNext(header string) string {
	if header == "" {
		return ""
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if strings.Contains(part, `rel="next"`) {
			// Extract URL between < and >.
			start := strings.Index(part, "<")
			end := strings.Index(part, ">")
			if start >= 0 && end > start {
				return part[start+1 : end]
			}
		}
	}
	return ""
}

func (c *Client) get(ctx context.Context, url string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	return c.do(req, out)
}

func (c *Client) post(ctx context.Context, url string, body interface{}, out interface{}) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *Client) delete(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return err
	}
	return c.do(req, nil)
}

func (c *Client) put(ctx context.Context, url string, body interface{}, out interface{}) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *Client) do(req *http.Request, out interface{}) error {
	req.Header.Set("PRIVATE-TOKEN", c.token)

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			// Clone the request for retry and restore body if consumed.
			req = req.Clone(req.Context())
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return fmt.Errorf("rewinding request body for retry: %w", err)
				}
				req.Body = body
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("HTTP request failed: %w", err)
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			_ = resp.Body.Close()
			if attempt >= maxRetries {
				return fmt.Errorf("GitLab API rate limited after %d retries", maxRetries)
			}
			wait := c.retryDelay(resp.Header.Get("Retry-After"))
			slog.Warn("GitLab rate limited, retrying",
				"attempt", attempt+1,
				"wait", wait,
			)
			select {
			case <-time.After(wait):
				continue
			case <-req.Context().Done():
				return req.Context().Err()
			}
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()
			return &APIError{StatusCode: resp.StatusCode, Body: string(body)}
		}

		defer func() { _ = resp.Body.Close() }()

		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				return fmt.Errorf("decoding response: %w", err)
			}
		}

		return nil
	}

	return fmt.Errorf("GitLab API rate limited after %d retries", maxRetries)
}

// retryDelay returns the delay before a 429 retry. Uses Retry-After header if valid,
// otherwise falls back to c.retryBaseMs (or defaultRetryMs if unset).
func (c *Client) retryDelay(retryAfter string) time.Duration {
	baseMs := c.retryBaseMs
	if baseMs <= 0 {
		baseMs = defaultRetryMs
	}
	if retryAfter == "" {
		return time.Duration(baseMs) * time.Millisecond
	}
	secs, err := strconv.Atoi(retryAfter)
	if err != nil || secs <= 0 {
		return time.Duration(baseMs) * time.Millisecond
	}
	if secs > 60 {
		secs = 60 // Cap at 60s to avoid excessive waits.
	}
	return time.Duration(secs) * time.Second
}
