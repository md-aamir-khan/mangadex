package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"mangadex.com/download/internal/downloader"
	"mangadex.com/download/internal/store"
)

const defaultDownloadLimit = 50

func newDownloadMangaCmd(dl Downloader) *cobra.Command {
	var (
		limit    int
		mangaDir string
	)

	cmd := &cobra.Command{
		Use:   "downloadmanga",
		Short: "Sync chapter metadata and download chapters as PDFs",
		RunE: func(cmd *cobra.Command, args []string) error {
			summary, err := dl.Download(cmd.Context(), mangaDir, downloader.Options{
				Limit: limit,
			})
			if err != nil {
				if errors.Is(err, store.ErrCacheNotFound) {
					return fmt.Errorf("%w\nhint: initialize the directory first with: mangadex initdir --id <manga-id> --dir %q", err, mangaDir)
				}
				return err
			}

			fmt.Fprintf(
				cmd.OutOrStdout(),
				"Done: synced %d new chapter(s), downloaded %d chapter(s), %d remaining in cache.\n",
				summary.Synced,
				summary.Downloaded,
				summary.Remaining,
			)
			return nil
		},
	}

	cmd.Flags().IntVar(&limit, "limit", defaultDownloadLimit, "Maximum number of chapters to download in this batch")
	cmd.Flags().StringVar(&mangaDir, "dir", "", "Initialized manga directory containing .cache.yaml")

	_ = cmd.MarkFlagRequired("dir")

	return cmd
}
