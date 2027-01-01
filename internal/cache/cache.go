package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OpticDiff/code-reviewer/v2/internal/diff"
	"github.com/OpticDiff/code-reviewer/v2/internal/model"
)

const SchemaVersion = "v1"

// Entry is a cached review result for a single file diff.
type Entry struct {
	Version   string          `json:"version"`
	Key       string          `json:"key"`
	FilePath  string          `json:"file_path"`
	DiffHash  string          `json:"diff_hash"`
	Model     string          `json:"model"`
	CreatedAt time.Time       `json:"created_at"`
	Findings  []model.Finding `json:"findings"`
}

// DiffHash computes a SHA-256 hash of a file diff (paths and diff contents).
func DiffHash(d diff.FileDiff) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s:%s\n%s", d.OldPath, d.NewPath, d.RawText())
	return hex.EncodeToString(h.Sum(nil))
}

// PromptHash computes a deterministic, collision-resistant identity hash from the
// custom prompt, platform mandates, review markdown, focus list, extra rules, and formatted rules.
// Length-prefixed encoding is used to prevent delimiter-aliasing collisions.
func PromptHash(customPrompt, platformReviewMD, reviewMD string, focus []string, extraRules, formattedRules string) string {
	h := sha256.New()
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s\n", len(s), s)
	}
	writeField(customPrompt)
	writeField(platformReviewMD)
	writeField(reviewMD)
	_, _ = fmt.Fprintf(h, "%d:\n", len(focus))
	for _, f := range focus {
		writeField(f)
	}
	writeField(extraRules)
	writeField(formattedRules)
	return hex.EncodeToString(h.Sum(nil))
}

// CacheKey computes a cache entry key combining diff hash, model identifier,
// prompt hash, and the current cache schema version.
func CacheKey(diffHash, model, promptHash string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s:%s:%s:%s", diffHash, model, promptHash, SchemaVersion)
	return hex.EncodeToString(h.Sum(nil))
}

type Cache struct {
	Dir    string
	MaxAge time.Duration
}

func New(dir string, maxAge time.Duration) (*Cache, error) {
	if dir == "" {
		userCacheDir, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("getting user cache dir: %w", err)
		}
		dir = filepath.Join(userCacheDir, "code-reviewer")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("creating cache dir: %w", err)
	}
	return &Cache{Dir: dir, MaxAge: maxAge}, nil
}

func (c *Cache) Lookup(key string) (*Entry, bool) {
	if len(key) < 2 {
		return nil, false
	}
	path := filepath.Join(c.Dir, SchemaVersion, key[:2], key+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}

	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, false
	}

	if entry.Version != SchemaVersion {
		return nil, false
	}

	if c.MaxAge > 0 && time.Since(entry.CreatedAt) > c.MaxAge {
		return nil, false
	}

	return &entry, true
}

func (c *Cache) Store(key string, entry Entry) error {
	if len(key) < 2 {
		return fmt.Errorf("invalid cache key")
	}
	
	entry.Version = SchemaVersion
	entry.Key = key
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	dirPath := filepath.Join(c.Dir, SchemaVersion, key[:2])
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return err
	}

	tempFile, err := os.CreateTemp(dirPath, key+".*.tmp")
	if err != nil {
		return err
	}
	tempName := tempFile.Name()
	
	if _, err := tempFile.Write(data); err != nil {
		_ = tempFile.Close() //nolint:errcheck
		_ = os.Remove(tempName) //nolint:errcheck
		return err
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close() //nolint:errcheck
		_ = os.Remove(tempName) //nolint:errcheck
		return err
	}
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempName) //nolint:errcheck
		return err
	}

	finalPath := filepath.Join(dirPath, key+".json")
	return os.Rename(tempName, finalPath)
}

func (c *Cache) Clear() error {
	return os.RemoveAll(filepath.Join(c.Dir, SchemaVersion))
}

func (c *Cache) Stats() (entries int, totalBytes int64, oldestTime time.Time, err error) {
	dir := filepath.Join(c.Dir, SchemaVersion)
	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".json") {
			entries++
			totalBytes += info.Size()
			modTime := info.ModTime()
			if oldestTime.IsZero() || modTime.Before(oldestTime) {
				oldestTime = modTime
			}
		}
		return nil
	})
	return
}

func Partition(diffs []diff.FileDiff, c *Cache, model, promptHash string) (uncached []diff.FileDiff, cachedFindings []model.Finding, cacheHits int, cacheKeys map[string]string) {
	return PartitionWithFilePrompt(diffs, c, model, func(diff.FileDiff) string { return promptHash })
}

// PartitionWithFilePrompt partitions file diffs into cached and uncached sets
// using a per-file prompt hash callback so file-scoped prompt hints (such as
// dismissed findings in a specific file) only affect that file's cache key.
func PartitionWithFilePrompt(diffs []diff.FileDiff, c *Cache, model string, promptHashForFile func(diff.FileDiff) string) (uncached []diff.FileDiff, cachedFindings []model.Finding, cacheHits int, cacheKeys map[string]string) {
	cacheKeys = make(map[string]string)
	for _, d := range diffs {
		dh := DiffHash(d)
		key := CacheKey(dh, model, promptHashForFile(d))
		cacheKeys[d.NewPath] = key

		if c != nil {
			if entry, ok := c.Lookup(key); ok {
				cachedFindings = append(cachedFindings, entry.Findings...)
				cacheHits++
				continue
			}
		}
		uncached = append(uncached, d)
	}
	return uncached, cachedFindings, cacheHits, cacheKeys
}
