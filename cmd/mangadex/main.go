package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"mangadex.com/download/internal/cli"
	"mangadex.com/download/internal/downloader"
	"mangadex.com/download/internal/mangadex"
	"mangadex.com/download/internal/pdf"
	"mangadex.com/download/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	client := mangadex.NewClient()
	cacheStore := store.NewYAMLStore()
	pdfConverter := pdf.NewImageMagickConverter()
	service := downloader.NewService(client, cacheStore, pdfConverter, logger)

	rootCmd := cli.NewRootCmd(cacheStore, service)
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
