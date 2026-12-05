package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"mangadex.com/download/internal/store"
)

func newInitDirCmd(initializer Initializer) *cobra.Command {
	var (
		mangaID  string
		mangaDir string
		language string
	)

	cmd := &cobra.Command{
		Use:   "initdir",
		Short: "Initialize a manga directory and .cache.yaml",
		RunE: func(cmd *cobra.Command, args []string) error {
			cache, err := initializer.Init(mangaDir, mangaID, language)
			if err != nil {
				return fmt.Errorf("initialize manga directory: %w", err)
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Initialized %s for manga %s (language: %s)\n", mangaDir, cache.MangaID, cache.Language)
			return nil
		},
	}

	cmd.Flags().StringVar(&mangaID, "id", "", "MangaDex UUID of the manga")
	cmd.Flags().StringVar(&mangaDir, "dir", "", "Target directory for downloading manga chapters")
	cmd.Flags().StringVar(&language, "lang", store.DefaultLanguage, "Translated language code to fetch")

	_ = cmd.MarkFlagRequired("id")
	_ = cmd.MarkFlagRequired("dir")

	return cmd
}
