package store

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// ErrCacheNotFound indicates that .cache.yaml does not exist in the target directory.
	ErrCacheNotFound = errors.New("cache file not found")
	// ErrCacheExists indicates that .cache.yaml already exists in the target directory.
	ErrCacheExists = errors.New("cache file already exists")
)

// YAMLStore manages .cache.yaml and directory state on the local filesystem.
type YAMLStore struct{}

// NewYAMLStore returns a new filesystem-backed YAMLStore.
func NewYAMLStore() *YAMLStore {
	return &YAMLStore{}
}

// CachePath returns the path to .cache.yaml within mangaDir.
func (s *YAMLStore) CachePath(mangaDir string) string {
	return filepath.Join(mangaDir, CacheFilename)
}

// TmpDir returns the staging directory path within mangaDir.
func (s *YAMLStore) TmpDir(mangaDir string) string {
	return filepath.Join(mangaDir, TmpDirName)
}

// PDFPath returns the sequential output PDF path for a chapter.
func (s *YAMLStore) PDFPath(mangaDir string, seqID int) string {
	return filepath.Join(mangaDir, fmt.Sprintf("%05d.pdf", seqID))
}

// Init creates mangaDir, its .tmp directory, and an initial .cache.yaml file.
func (s *YAMLStore) Init(mangaDir, mangaID, language string) (*MangaCache, error) {
	if strings.TrimSpace(mangaDir) == "" {
		return nil, errors.New("manga directory must not be empty")
	}
	if strings.TrimSpace(mangaID) == "" {
		return nil, errors.New("manga ID must not be empty")
	}
	if strings.TrimSpace(language) == "" {
		language = DefaultLanguage
	}

	cachePath := s.CachePath(mangaDir)
	if _, err := os.Stat(cachePath); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrCacheExists, cachePath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check cache file: %w", err)
	}

	if err := os.MkdirAll(s.TmpDir(mangaDir), 0o755); err != nil {
		return nil, fmt.Errorf("create manga directories: %w", err)
	}

	cache := &MangaCache{
		SchemaVersion: CurrentSchemaVersion,
		MangaID:       mangaID,
		Language:      language,
		Offset:        0,
		ChaptersInfo:  []*ChapterRecord{},
	}

	if err := s.Save(mangaDir, cache); err != nil {
		return nil, err
	}

	return cache, nil
}

// Load reads .cache.yaml from mangaDir, ensures .tmp exists, and migrates legacy caches.
func (s *YAMLStore) Load(mangaDir string) (*MangaCache, error) {
	cachePath := s.CachePath(mangaDir)
	data, err := os.ReadFile(cachePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrCacheNotFound, cachePath)
		}
		return nil, fmt.Errorf("read cache file %s: %w", cachePath, err)
	}

	var cache MangaCache
	if err := yaml.Unmarshal(data, &cache); err != nil {
		return nil, fmt.Errorf("parse cache file %s: %w", cachePath, err)
	}

	if strings.TrimSpace(cache.MangaID) == "" {
		return nil, fmt.Errorf("invalid cache file %s: missing manga id", cachePath)
	}

	if err := os.MkdirAll(s.TmpDir(mangaDir), 0o755); err != nil {
		return nil, fmt.Errorf("ensure tmp directory: %w", err)
	}

	if cache.Language == "" {
		cache.Language = DefaultLanguage
	}

	if cache.SchemaVersion < CurrentSchemaVersion {
		migrateLegacyCache(&cache)
	}

	return &cache, nil
}

// Save atomically persists cache to .cache.yaml in mangaDir.
func (s *YAMLStore) Save(mangaDir string, cache *MangaCache) error {
	if cache == nil {
		return errors.New("cache must not be nil")
	}

	bytes, err := yaml.Marshal(cache)
	if err != nil {
		return fmt.Errorf("marshal cache yaml: %w", err)
	}

	cachePath := s.CachePath(mangaDir)
	tmpFile, err := os.CreateTemp(mangaDir, CacheFilename+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp cache file: %w", err)
	}
	tmpPath := tmpFile.Name()

	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return fmt.Errorf("chmod temp cache file: %w", err)
	}
	if _, err := tmpFile.Write(bytes); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return fmt.Errorf("write temp cache file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return fmt.Errorf("sync temp cache file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp cache file: %w", err)
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		cleanup()
		return fmt.Errorf("replace cache file: %w", err)
	}

	return nil
}

func migrateLegacyCache(cache *MangaCache) {
	// Legacy caches tracked offset against an unfiltered multi-language feed.
	// Resetting offset to 0 while populating ChapterID from legacy URLs lets
	// the sync loop deduplicate existing chapters without losing download state.
	for _, ch := range cache.ChaptersInfo {
		if ch.ChapterID == "" && ch.URL != "" {
			ch.ChapterID = extractChapterIDFromLegacyURL(ch.URL)
		}
	}
	cache.Offset = 0
	cache.SchemaVersion = CurrentSchemaVersion
	cache.Migrated = true
}

func extractChapterIDFromLegacyURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimRight(u.Path, "/")
	const prefix = "/at-home/server/"
	idx := strings.Index(trimmed, prefix)
	if idx == -1 {
		return ""
	}
	rest := trimmed[idx+len(prefix):]
	if slash := strings.Index(rest, "/"); slash != -1 {
		rest = rest[:slash]
	}
	return rest
}
