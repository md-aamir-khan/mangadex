package cli

import (
	"context"

	"github.com/spf13/cobra"

	"mangadex.com/download/internal/downloader"
	"mangadex.com/download/internal/store"
)

// Initializer creates a new manga download directory and cache file.
type Initializer interface {
	Init(mangaDir, mangaID, language string) (*store.MangaCache, error)
}

// Downloader runs chapter syncing and PDF downloads for a manga directory.
type Downloader interface {
	Download(ctx context.Context, mangaDir string, opts downloader.Options) (*downloader.Summary, error)
}

// NewRootCmd constructs the root Cobra command with all subcommands attached.
func NewRootCmd(initializer Initializer, dl Downloader) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "mangadex",
		Short:         "Download MangaDex manga chapters as PDFs",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.AddCommand(newInitDirCmd(initializer))
	rootCmd.AddCommand(newDownloadMangaCmd(dl))

	return rootCmd
}
