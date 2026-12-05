package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mangadex.com/download/internal/mangadex"
	"mangadex.com/download/internal/store"
)

type fakeClient struct {
	feedPages       map[int]*mangadex.FeedPage
	atHomeByChapter map[string]*mangadex.AtHomeServer
	failImageURL    string
	downloadCalls   int
}

func (f *fakeClient) GetFeed(_ context.Context, _ string, opts mangadex.FeedOptions) (*mangadex.FeedPage, error) {
	if page, ok := f.feedPages[opts.Offset]; ok {
		return page, nil
	}
	return &mangadex.FeedPage{RawCount: 0, Total: 0}, nil
}

func (f *fakeClient) GetAtHomeServer(_ context.Context, chapterID string) (*mangadex.AtHomeServer, error) {
	if s, ok := f.atHomeByChapter[chapterID]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("unexpected chapter %s", chapterID)
}

func (f *fakeClient) DownloadImage(ctx context.Context, imageURL string, dst io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.downloadCalls++
	if f.failImageURL != "" && imageURL == f.failImageURL {
		return errors.New("simulated network error")
	}
	_, err := dst.Write([]byte("img-bytes:" + imageURL))
	return err
}

type fakePDFConverter struct {
	calls   []pdfCall
	failErr error
}

type pdfCall struct {
	imagePaths []string
	outputPDF  string
}

func (f *fakePDFConverter) ImagesToPDF(_ context.Context, imagePaths []string, outputPDF string) error {
	copied := make([]string, len(imagePaths))
	copy(copied, imagePaths)
	f.calls = append(f.calls, pdfCall{imagePaths: copied, outputPDF: outputPDF})
	if f.failErr != nil {
		return f.failErr
	}
	return os.WriteFile(outputPDF, []byte("%PDF-1.4 fake"), 0o644)
}

func TestService_DownloadMultiPageAndResume(t *testing.T) {
	dir := t.TempDir()
	yamlStore := store.NewYAMLStore()
	if _, err := yamlStore.Init(dir, "manga-1", "en"); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	client := &fakeClient{
		feedPages: map[int]*mangadex.FeedPage{
			0: {
				Chapters: []mangadex.Chapter{
					{ID: "ch-1", Chapter: "1", Title: "One", Pages: 2},
					{ID: "ch-2", Chapter: "2", Title: "Two", Pages: 1},
				},
				RawCount: 2,
				Total:    3,
			},
			2: {
				Chapters: []mangadex.Chapter{
					{ID: "ch-3", Chapter: "3", Title: "Three", Pages: 1},
				},
				RawCount: 1,
				Total:    3,
			},
		},
		atHomeByChapter: map[string]*mangadex.AtHomeServer{
			"ch-1": {BaseURL: "https://cdn.test", Hash: "h1", Files: []string{"p1.jpg", "p2.png"}},
			"ch-2": {BaseURL: "https://cdn.test", Hash: "h2", Files: []string{"p1.webp"}},
			"ch-3": {BaseURL: "https://cdn.test", Hash: "h3", Files: []string{"p1.png"}},
		},
	}

	pdfConv := &fakePDFConverter{}
	svc := NewService(client, yamlStore, pdfConv, nil)
	svc.feedLimit = 2

	// First run: limit=2 should download ch-1 and ch-2.
	summary1, err := svc.Download(context.Background(), dir, Options{Limit: 2})
	if err != nil {
		t.Fatalf("Download run 1 failed: %v", err)
	}
	if summary1.Synced != 2 || summary1.Downloaded != 2 || summary1.Remaining != 0 {
		t.Fatalf("unexpected summary1: %+v", summary1)
	}

	// Verify file extensions were preserved in imagePaths passed to PDF converter.
	if len(pdfConv.calls) != 2 {
		t.Fatalf("expected 2 PDF calls, got %d", len(pdfConv.calls))
	}
	if !strings.HasSuffix(pdfConv.calls[0].imagePaths[0], "0001.jpg") ||
		!strings.HasSuffix(pdfConv.calls[0].imagePaths[1], "0002.png") {
		t.Errorf("unexpected ch-1 image paths: %v", pdfConv.calls[0].imagePaths)
	}
	if !strings.HasSuffix(pdfConv.calls[1].imagePaths[0], "0001.webp") {
		t.Errorf("unexpected ch-2 image paths: %v", pdfConv.calls[1].imagePaths)
	}

	// Second run: limit=5 should sync ch-3, download only ch-3, and stop at feed end.
	summary2, err := svc.Download(context.Background(), dir, Options{Limit: 5})
	if err != nil {
		t.Fatalf("Download run 2 failed: %v", err)
	}
	if summary2.Synced != 1 || summary2.Downloaded != 1 || summary2.Remaining != 0 {
		t.Fatalf("unexpected summary2: %+v", summary2)
	}

	cache, err := yamlStore.Load(dir)
	if err != nil {
		t.Fatalf("Load cache failed: %v", err)
	}
	if len(cache.ChaptersInfo) != 3 {
		t.Fatalf("expected 3 chapters in cache, got %d", len(cache.ChaptersInfo))
	}
	for i, ch := range cache.ChaptersInfo {
		if !ch.Downloaded || ch.SeqID != i+1 {
			t.Errorf("chapter %d unexpected state: %+v", i, ch)
		}
		if _, err := os.Stat(yamlStore.PDFPath(dir, ch.SeqID)); err != nil {
			t.Errorf("expected PDF %s to exist: %v", yamlStore.PDFPath(dir, ch.SeqID), err)
		}
	}
}

func TestService_PageFailureDoesNotCreatePDFOrMarkDownloaded(t *testing.T) {
	dir := t.TempDir()
	yamlStore := store.NewYAMLStore()
	if _, err := yamlStore.Init(dir, "manga-1", "en"); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	client := &fakeClient{
		feedPages: map[int]*mangadex.FeedPage{
			0: {
				Chapters: []mangadex.Chapter{{ID: "ch-1", Chapter: "1", Pages: 2}},
				RawCount: 1,
				Total:    1,
			},
		},
		atHomeByChapter: map[string]*mangadex.AtHomeServer{
			"ch-1": {BaseURL: "https://cdn.test", Hash: "h1", Files: []string{"1.png", "2.png"}},
		},
		failImageURL: "https://cdn.test/data/h1/2.png",
	}

	pdfConv := &fakePDFConverter{}
	svc := NewService(client, yamlStore, pdfConv, nil)

	_, err := svc.Download(context.Background(), dir, Options{Limit: 1})
	if err == nil {
		t.Fatal("expected error when page 2 fails")
	}

	if len(pdfConv.calls) != 0 {
		t.Errorf("PDF converter must not be called on failed page download, got %d calls", len(pdfConv.calls))
	}

	cache, err := yamlStore.Load(dir)
	if err != nil {
		t.Fatalf("Load cache failed: %v", err)
	}
	if len(cache.ChaptersInfo) != 1 || cache.ChaptersInfo[0].Downloaded {
		t.Fatalf("chapter must remain Downloaded=false after failure: %+v", cache.ChaptersInfo)
	}

	// Staging directory should be cleaned up.
	if _, err := os.Stat(filepath.Join(yamlStore.TmpDir(dir), "ch-1")); !os.IsNotExist(err) {
		t.Errorf("expected staging directory to be cleaned up, stat err=%v", err)
	}
}

func TestService_PDFFailureLeavesChapterPending(t *testing.T) {
	dir := t.TempDir()
	yamlStore := store.NewYAMLStore()
	if _, err := yamlStore.Init(dir, "manga-1", "en"); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	client := &fakeClient{
		feedPages: map[int]*mangadex.FeedPage{
			0: {
				Chapters: []mangadex.Chapter{{ID: "ch-1", Chapter: "1", Pages: 1}},
				RawCount: 1,
				Total:    1,
			},
		},
		atHomeByChapter: map[string]*mangadex.AtHomeServer{
			"ch-1": {BaseURL: "https://cdn.test", Hash: "h1", Files: []string{"1.png"}},
		},
	}

	pdfConv := &fakePDFConverter{failErr: errors.New("magick failed")}
	svc := NewService(client, yamlStore, pdfConv, nil)

	if _, err := svc.Download(context.Background(), dir, Options{Limit: 1}); err == nil {
		t.Fatal("expected error when PDF conversion fails")
	}

	cache, err := yamlStore.Load(dir)
	if err != nil {
		t.Fatalf("Load cache failed: %v", err)
	}
	if cache.ChaptersInfo[0].Downloaded {
		t.Errorf("chapter must not be marked downloaded when PDF conversion fails")
	}
}

func TestService_LegacyCacheDeduplicatesOnResync(t *testing.T) {
	dir := t.TempDir()
	yamlStore := store.NewYAMLStore()

	legacyYAML := `offset: 99
id: manga-1
chaptersInfo:
  - id: 1
    url: https://api.mangadex.org/at-home/server/ch-1?forcePort443=false
    downloaded: true
`
	if err := os.WriteFile(yamlStore.CachePath(dir), []byte(legacyYAML), 0o644); err != nil {
		t.Fatalf("write legacy cache: %v", err)
	}

	client := &fakeClient{
		feedPages: map[int]*mangadex.FeedPage{
			0: {
				Chapters: []mangadex.Chapter{
					{ID: "ch-1", Chapter: "1", Pages: 1},
					{ID: "ch-2", Chapter: "2", Pages: 1},
				},
				RawCount: 2,
				Total:    2,
			},
		},
		atHomeByChapter: map[string]*mangadex.AtHomeServer{
			"ch-2": {BaseURL: "https://cdn.test", Hash: "h2", Files: []string{"1.png"}},
		},
	}

	pdfConv := &fakePDFConverter{}
	svc := NewService(client, yamlStore, pdfConv, nil)

	summary, err := svc.Download(context.Background(), dir, Options{Limit: 1})
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}

	if summary.Synced != 1 || summary.Downloaded != 1 {
		t.Fatalf("expected 1 new chapter synced and downloaded, got %+v", summary)
	}

	cache, err := yamlStore.Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cache.ChaptersInfo) != 2 {
		t.Fatalf("expected 2 chapters without duplicates, got %d", len(cache.ChaptersInfo))
	}
	if cache.ChaptersInfo[0].SeqID != 1 || cache.ChaptersInfo[0].ChapterID != "ch-1" || !cache.ChaptersInfo[0].Downloaded {
		t.Errorf("legacy chapter 1 altered unexpectedly: %+v", cache.ChaptersInfo[0])
	}
	if cache.ChaptersInfo[1].SeqID != 2 || cache.ChaptersInfo[1].ChapterID != "ch-2" || !cache.ChaptersInfo[1].Downloaded {
		t.Errorf("new chapter 2 unexpected: %+v", cache.ChaptersInfo[1])
	}
}
