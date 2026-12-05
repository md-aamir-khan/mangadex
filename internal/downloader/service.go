package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"mangadex.com/download/internal/mangadex"
	"mangadex.com/download/internal/store"
)

// Client is the narrow MangaDex API interface required by Service.
type Client interface {
	GetFeed(ctx context.Context, mangaID string, opts mangadex.FeedOptions) (*mangadex.FeedPage, error)
	GetAtHomeServer(ctx context.Context, chapterID string) (*mangadex.AtHomeServer, error)
	DownloadImage(ctx context.Context, imageURL string, dst io.Writer) error
}

// Store is the narrow cache persistence interface required by Service.
type Store interface {
	Load(mangaDir string) (*store.MangaCache, error)
	Save(mangaDir string, cache *store.MangaCache) error
	TmpDir(mangaDir string) string
	PDFPath(mangaDir string, seqID int) string
}

// PDFConverter turns ordered page image files into a chapter PDF.
type PDFConverter interface {
	ImagesToPDF(ctx context.Context, imagePaths []string, outputPDF string) error
}

// Options controls a single download run.
type Options struct {
	Limit int
}

// Summary reports the outcome of a download run.
type Summary struct {
	Synced     int
	Downloaded int
	Remaining  int
}

// Service orchestrates feed synchronization, page downloading, and PDF assembly.
type Service struct {
	client    Client
	store     Store
	pdf       PDFConverter
	logger    *slog.Logger
	feedLimit int
}

// NewService creates a Service with the provided dependencies.
func NewService(client Client, cacheStore Store, pdfConv PDFConverter, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Service{
		client:    client,
		store:     cacheStore,
		pdf:       pdfConv,
		logger:    logger,
		feedLimit: mangadex.DefaultFeedLimit,
	}
}

// Download syncs missing chapter metadata and downloads up to opts.Limit pending chapters.
func (s *Service) Download(ctx context.Context, mangaDir string, opts Options) (*Summary, error) {
	if opts.Limit <= 0 {
		return nil, fmt.Errorf("limit must be greater than 0, got %d", opts.Limit)
	}

	cache, err := s.store.Load(mangaDir)
	if err != nil {
		return nil, fmt.Errorf("load manga cache: %w", err)
	}

	if cache.Migrated {
		s.logger.Info("migrated legacy cache to schema v2", "manga_id", cache.MangaID, "chapters", len(cache.ChaptersInfo))
		cache.Migrated = false
		if err := s.store.Save(mangaDir, cache); err != nil {
			return nil, fmt.Errorf("save migrated cache: %w", err)
		}
	}

	synced, err := s.syncChapters(ctx, cache, opts.Limit, mangaDir)
	if err != nil {
		return nil, err
	}

	downloaded := 0
	tmpRoot := s.store.TmpDir(mangaDir)

	for _, ch := range cache.ChaptersInfo {
		if ch.Downloaded {
			continue
		}
		if downloaded >= opts.Limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return &Summary{
				Synced:     synced,
				Downloaded: downloaded,
				Remaining:  cache.PendingCount(),
			}, err
		}

		if strings.TrimSpace(ch.ChapterID) == "" {
			return nil, fmt.Errorf("chapter record #%d is missing chapterId", ch.SeqID)
		}

		pdfPath := s.store.PDFPath(mangaDir, ch.SeqID)
		s.logger.Info("downloading chapter",
			"seq_id", ch.SeqID,
			"chapter_id", ch.ChapterID,
			"chapter", ch.Chapter,
			"output", pdfPath,
		)

		if err := s.downloadAndConvertChapter(ctx, tmpRoot, ch.ChapterID, pdfPath); err != nil {
			return &Summary{
				Synced:     synced,
				Downloaded: downloaded,
				Remaining:  cache.PendingCount(),
			}, fmt.Errorf("chapter #%d (%s): %w", ch.SeqID, ch.ChapterID, err)
		}

		ch.Downloaded = true
		if err := s.store.Save(mangaDir, cache); err != nil {
			return nil, fmt.Errorf("persist cache after chapter #%d: %w", ch.SeqID, err)
		}

		s.logger.Info("created chapter PDF", "seq_id", ch.SeqID, "output", pdfPath)
		downloaded++
	}

	return &Summary{
		Synced:     synced,
		Downloaded: downloaded,
		Remaining:  cache.PendingCount(),
	}, nil
}

func (s *Service) syncChapters(ctx context.Context, cache *store.MangaCache, targetPending int, mangaDir string) (int, error) {
	synced := 0

	for cache.PendingCount() < targetPending {
		if err := ctx.Err(); err != nil {
			return synced, err
		}

		s.logger.Debug("fetching manga feed page",
			"manga_id", cache.MangaID,
			"language", cache.Language,
			"offset", cache.Offset,
			"limit", s.feedLimit,
		)

		page, err := s.client.GetFeed(ctx, cache.MangaID, mangadex.FeedOptions{
			Language: cache.Language,
			Limit:    s.feedLimit,
			Offset:   cache.Offset,
		})
		if err != nil {
			return synced, fmt.Errorf("sync chapter list at offset %d: %w", cache.Offset, err)
		}

		if page.RawCount == 0 {
			s.logger.Info("reached end of manga feed", "offset", cache.Offset)
			break
		}

		cache.Offset += page.RawCount

		for _, ch := range page.Chapters {
			if cache.HasChapterID(ch.ID) {
				continue
			}
			cache.ChaptersInfo = append(cache.ChaptersInfo, &store.ChapterRecord{
				SeqID:      cache.NextSeqID(),
				ChapterID:  ch.ID,
				Volume:     ch.Volume,
				Chapter:    ch.Chapter,
				Title:      ch.Title,
				Downloaded: false,
			})
			synced++
		}

		if err := s.store.Save(mangaDir, cache); err != nil {
			return synced, fmt.Errorf("save cache after syncing feed: %w", err)
		}

		if page.Total > 0 && cache.Offset >= page.Total {
			s.logger.Info("reached end of manga feed", "offset", cache.Offset, "total", page.Total)
			break
		}
	}

	return synced, nil
}

func (s *Service) downloadAndConvertChapter(ctx context.Context, tmpRoot, chapterID, pdfPath string) error {
	atHome, err := s.client.GetAtHomeServer(ctx, chapterID)
	if err != nil {
		return fmt.Errorf("resolve at-home server: %w", err)
	}

	imageURLs := atHome.ImageURLs()
	if len(imageURLs) == 0 {
		return errors.New("chapter has no downloadable pages")
	}

	stagingDir := filepath.Join(tmpRoot, chapterID)
	if err := os.RemoveAll(stagingDir); err != nil {
		return fmt.Errorf("clean staging dir: %w", err)
	}
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(stagingDir)
	}()

	imagePaths := make([]string, 0, len(imageURLs))
	for idx, imgURL := range imageURLs {
		if err := ctx.Err(); err != nil {
			return err
		}

		ext := safeImageExtension(atHome.Files[idx])
		imgPath := filepath.Join(stagingDir, fmt.Sprintf("%04d%s", idx+1, ext))

		if err := s.downloadPageToFile(ctx, imgURL, imgPath); err != nil {
			return fmt.Errorf("download page %d/%d: %w", idx+1, len(imageURLs), err)
		}

		imagePaths = append(imagePaths, imgPath)
	}

	if err := s.pdf.ImagesToPDF(ctx, imagePaths, pdfPath); err != nil {
		return fmt.Errorf("build PDF: %w", err)
	}

	return nil
}

func (s *Service) downloadPageToFile(ctx context.Context, imgURL, dstPath string) error {
	f, err := os.Create(dstPath)
	if err != nil {
		return fmt.Errorf("create page file %s: %w", dstPath, err)
	}

	downloadErr := s.client.DownloadImage(ctx, imgURL, f)
	closeErr := f.Close()

	if downloadErr != nil {
		_ = os.Remove(dstPath)
		return downloadErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("close page file %s: %w", dstPath, closeErr)
	}

	return nil
}

func safeImageExtension(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return ext
	default:
		return ".img"
	}
}
