package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestYAMLStore_InitAndLoad(t *testing.T) {
	s := NewYAMLStore()
	dir := filepath.Join(t.TempDir(), "nested", "manga")

	created, err := s.Init(dir, "manga-uuid-1", "")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if created.Language != DefaultLanguage || created.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("unexpected initialized cache: %+v", created)
	}

	// Second Init must fail cleanly.
	if _, err := s.Init(dir, "manga-uuid-1", "en"); !errors.Is(err, ErrCacheExists) {
		t.Fatalf("expected ErrCacheExists, got %v", err)
	}

	loaded, err := s.Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.MangaID != "manga-uuid-1" || loaded.Migrated {
		t.Errorf("unexpected loaded cache: %+v", loaded)
	}
	if _, err := os.Stat(s.TmpDir(dir)); err != nil {
		t.Errorf("expected .tmp directory to exist: %v", err)
	}
}

func TestYAMLStore_LoadMissingCache(t *testing.T) {
	s := NewYAMLStore()
	_, err := s.Load(t.TempDir())
	if !errors.Is(err, ErrCacheNotFound) {
		t.Fatalf("expected ErrCacheNotFound, got %v", err)
	}
}

func TestYAMLStore_AtomicSaveTruncatesShorterContent(t *testing.T) {
	s := NewYAMLStore()
	dir := t.TempDir()

	cache, err := s.Init(dir, "manga-1", "en")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	cache.ChaptersInfo = []*ChapterRecord{
		{SeqID: 1, ChapterID: "ch-1", Title: "Very Long Chapter Title Number One", Downloaded: true},
		{SeqID: 2, ChapterID: "ch-2", Title: "Very Long Chapter Title Number Two", Downloaded: false},
	}
	if err := s.Save(dir, cache); err != nil {
		t.Fatalf("Save 1 failed: %v", err)
	}

	// Save a much shorter cache and verify no trailing garbage corrupts YAML.
	cache.ChaptersInfo = []*ChapterRecord{
		{SeqID: 1, ChapterID: "ch-1", Downloaded: true},
	}
	if err := s.Save(dir, cache); err != nil {
		t.Fatalf("Save 2 failed: %v", err)
	}

	reloaded, err := s.Load(dir)
	if err != nil {
		t.Fatalf("Load after shorter Save failed: %v", err)
	}
	if len(reloaded.ChaptersInfo) != 1 || reloaded.ChaptersInfo[0].ChapterID != "ch-1" {
		t.Fatalf("unexpected reloaded chapters: %+v", reloaded.ChaptersInfo)
	}
}

func TestYAMLStore_MigratesLegacyCache(t *testing.T) {
	s := NewYAMLStore()
	dir := t.TempDir()

	legacyYAML := `downloadedWebsiteIndices: []
offset: 150
nextIdToCreatePDF: 1
id: bb71e1b9-8773-4b44-85b2-68ed44d124eb
url: https://api.mangadex.org/manga/bb71e1b9-8773-4b44-85b2-68ed44d124eb/feed?limit=96&offset=0
chaptersInfo:
  - id: 1
    url: https://api.mangadex.org/at-home/server/cb8e1dfb-c239-43bb-be61-99aad40ba5b5?forcePort443=false
    downloaded: true
  - id: 2
    url: https://api.mangadex.org/at-home/server/af7a8fe7-d4b9-4515-a781-d58d2d395908?forcePort443=false
    downloaded: false
`
	if err := os.WriteFile(s.CachePath(dir), []byte(legacyYAML), 0o644); err != nil {
		t.Fatalf("write legacy cache: %v", err)
	}

	cache, err := s.Load(dir)
	if err != nil {
		t.Fatalf("Load legacy cache failed: %v", err)
	}

	if !cache.Migrated {
		t.Errorf("expected Migrated=true")
	}
	if cache.SchemaVersion != CurrentSchemaVersion {
		t.Errorf("expected SchemaVersion=%d, got %d", CurrentSchemaVersion, cache.SchemaVersion)
	}
	if cache.Offset != 0 {
		t.Errorf("expected legacy Offset to reset to 0, got %d", cache.Offset)
	}
	if cache.Language != DefaultLanguage {
		t.Errorf("expected Language=%q, got %q", DefaultLanguage, cache.Language)
	}
	if len(cache.ChaptersInfo) != 2 {
		t.Fatalf("expected 2 chapters, got %d", len(cache.ChaptersInfo))
	}
	if cache.ChaptersInfo[0].ChapterID != "cb8e1dfb-c239-43bb-be61-99aad40ba5b5" || !cache.ChaptersInfo[0].Downloaded {
		t.Errorf("unexpected chapter 0: %+v", cache.ChaptersInfo[0])
	}
	if cache.ChaptersInfo[1].ChapterID != "af7a8fe7-d4b9-4515-a781-d58d2d395908" || cache.ChaptersInfo[1].Downloaded {
		t.Errorf("unexpected chapter 1: %+v", cache.ChaptersInfo[1])
	}
	if cache.PendingCount() != 1 || cache.NextSeqID() != 3 {
		t.Errorf("unexpected PendingCount=%d NextSeqID=%d", cache.PendingCount(), cache.NextSeqID())
	}
}
