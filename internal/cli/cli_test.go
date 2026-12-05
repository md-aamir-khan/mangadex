package cli

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mangadex.com/download/internal/downloader"
	"mangadex.com/download/internal/store"
)

type stubDownloader struct {
	gotDir   string
	gotLimit int
	summary  *downloader.Summary
	err      error
}

func (s *stubDownloader) Download(_ context.Context, mangaDir string, opts downloader.Options) (*downloader.Summary, error) {
	s.gotDir = mangaDir
	s.gotLimit = opts.Limit
	if s.err != nil {
		return nil, s.err
	}
	return s.summary, nil
}

func TestCLI_InitDirCreatesCache(t *testing.T) {
	yamlStore := store.NewYAMLStore()
	dl := &stubDownloader{}
	cmd := NewRootCmd(yamlStore, dl)

	dir := filepath.Join(t.TempDir(), "berserk")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"initdir", "--id", "manga-uuid-99", "--dir", dir})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("initdir failed: %v", err)
	}

	if !strings.Contains(out.String(), "Initialized") {
		t.Errorf("unexpected output: %q", out.String())
	}

	cache, err := yamlStore.Load(dir)
	if err != nil {
		t.Fatalf("expected cache to be created: %v", err)
	}
	if cache.MangaID != "manga-uuid-99" || cache.Language != "en" {
		t.Errorf("unexpected cache contents: %+v", cache)
	}
}

func TestCLI_DownloadMangaSuccessAndDefaultLimit(t *testing.T) {
	yamlStore := store.NewYAMLStore()
	dl := &stubDownloader{
		summary: &downloader.Summary{Synced: 10, Downloaded: 5, Remaining: 5},
	}
	cmd := NewRootCmd(yamlStore, dl)

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"downloadmanga", "--dir", "/tmp/some-manga"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("downloadmanga failed: %v", err)
	}

	if dl.gotDir != "/tmp/some-manga" {
		t.Errorf("expected dir /tmp/some-manga, got %q", dl.gotDir)
	}
	if dl.gotLimit != defaultDownloadLimit {
		t.Errorf("expected default limit %d, got %d", defaultDownloadLimit, dl.gotLimit)
	}
	if !strings.Contains(out.String(), "downloaded 5 chapter(s)") {
		t.Errorf("unexpected output: %q", out.String())
	}
}

func TestCLI_DownloadMangaMissingCacheSuggestsInitDir(t *testing.T) {
	yamlStore := store.NewYAMLStore()
	dl := &stubDownloader{
		err: fmt.Errorf("load manga cache: %w", store.ErrCacheNotFound),
	}
	cmd := NewRootCmd(yamlStore, dl)

	cmd.SetArgs([]string{"downloadmanga", "--dir", "/tmp/uninitialized", "--limit", "5"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for missing cache")
	}
	if !strings.Contains(err.Error(), "initdir") {
		t.Errorf("expected error to suggest initdir, got: %v", err)
	}
}
