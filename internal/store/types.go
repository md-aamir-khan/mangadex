package store

const (
	CurrentSchemaVersion = 2
	CacheFilename        = ".cache.yaml"
	TmpDirName           = ".tmp"
	DefaultLanguage      = "en"
)

// ChapterRecord represents one tracked chapter in .cache.yaml.
type ChapterRecord struct {
	SeqID      int    `yaml:"id"`
	ChapterID  string `yaml:"chapterId,omitempty"`
	URL        string `yaml:"url,omitempty"`
	Volume     string `yaml:"volume,omitempty"`
	Chapter    string `yaml:"chapter,omitempty"`
	Title      string `yaml:"title,omitempty"`
	Downloaded bool   `yaml:"downloaded"`
}

// MangaCache stores per-manga download progress in .cache.yaml.
type MangaCache struct {
	SchemaVersion int              `yaml:"schemaVersion,omitempty"`
	MangaID       string           `yaml:"id"`
	Language      string           `yaml:"language,omitempty"`
	Offset        int              `yaml:"offset"`
	URL           string           `yaml:"url,omitempty"`
	ChaptersInfo  []*ChapterRecord `yaml:"chaptersInfo"`

	// Migrated is true when Load upgraded a legacy cache in memory.
	Migrated bool `yaml:"-"`
}

// PendingCount returns the number of recorded chapters not yet downloaded.
func (m *MangaCache) PendingCount() int {
	count := 0
	for _, ch := range m.ChaptersInfo {
		if !ch.Downloaded {
			count++
		}
	}
	return count
}

// NextSeqID returns the next sequential PDF ID to assign to a newly discovered chapter.
func (m *MangaCache) NextSeqID() int {
	maxID := 0
	for _, ch := range m.ChaptersInfo {
		if ch.SeqID > maxID {
			maxID = ch.SeqID
		}
	}
	return maxID + 1
}

// HasChapterID reports whether chapterID is already tracked in ChaptersInfo.
func (m *MangaCache) HasChapterID(chapterID string) bool {
	if chapterID == "" {
		return false
	}
	for _, ch := range m.ChaptersInfo {
		if ch.ChapterID == chapterID {
			return true
		}
	}
	return false
}
