package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Converter turns an ordered slice of image file paths into a PDF file.
type Converter interface {
	ImagesToPDF(ctx context.Context, imagePaths []string, outputPDF string) error
}

// ImageMagickConverter implements Converter using the ImageMagick CLI (`magick`).
type ImageMagickConverter struct {
	Binary string
}

// NewImageMagickConverter creates an ImageMagickConverter using the default `magick` binary.
func NewImageMagickConverter() *ImageMagickConverter {
	return &ImageMagickConverter{Binary: "magick"}
}

// ImagesToPDF converts imagePaths (in the given order) into outputPDF atomically.
func (c *ImageMagickConverter) ImagesToPDF(ctx context.Context, imagePaths []string, outputPDF string) error {
	if len(imagePaths) == 0 {
		return errors.New("no input images provided for PDF conversion")
	}
	if strings.TrimSpace(outputPDF) == "" {
		return errors.New("output PDF path must not be empty")
	}

	bin := c.Binary
	if bin == "" {
		bin = "magick"
	}

	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("imagemagick binary %q not found in PATH: %w", bin, err)
	}

	outDir := filepath.Dir(outputPDF)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("ensure output directory: %w", err)
	}

	tmpPDF := filepath.Join(outDir, fmt.Sprintf(".%s.tmp.pdf", filepath.Base(outputPDF)))
	_ = os.Remove(tmpPDF)

	args := make([]string, 0, len(imagePaths)+1)
	args = append(args, imagePaths...)
	args = append(args, tmpPDF)

	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPDF)
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("convert images to PDF with %s: %w (stderr: %s)", bin, err, msg)
		}
		return fmt.Errorf("convert images to PDF with %s: %w", bin, err)
	}

	if err := os.Rename(tmpPDF, outputPDF); err != nil {
		_ = os.Remove(tmpPDF)
		return fmt.Errorf("finalize output PDF %s: %w", outputPDF, err)
	}

	return nil
}
