package pdf

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestImageMagickConverter_Validation(t *testing.T) {
	conv := NewImageMagickConverter()

	if err := conv.ImagesToPDF(context.Background(), nil, filepath.Join(t.TempDir(), "out.pdf")); err == nil {
		t.Fatal("expected error for empty imagePaths")
	}

	if err := conv.ImagesToPDF(context.Background(), []string{"a.png"}, ""); err == nil {
		t.Fatal("expected error for empty outputPDF")
	}

	missing := &ImageMagickConverter{Binary: "nonexistent-magick-binary-xyz"}
	if err := missing.ImagesToPDF(context.Background(), []string{"a.png"}, filepath.Join(t.TempDir(), "out.pdf")); err == nil {
		t.Fatal("expected error for missing binary")
	}
}

func TestImageMagickConverter_GeneratesValidPDF(t *testing.T) {
	if _, err := exec.LookPath("magick"); err != nil {
		t.Skip("magick binary not available in PATH")
	}

	dir := t.TempDir()
	img1 := filepath.Join(dir, "0001.png")
	img2 := filepath.Join(dir, "0002.png")
	writeSolidPNG(t, img1, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	writeSolidPNG(t, img2, color.RGBA{R: 0, G: 0, B: 255, A: 255})

	outPDF := filepath.Join(dir, "00001.pdf")
	conv := NewImageMagickConverter()

	if err := conv.ImagesToPDF(context.Background(), []string{img1, img2}, outPDF); err != nil {
		t.Fatalf("ImagesToPDF failed: %v", err)
	}

	data, err := os.ReadFile(outPDF)
	if err != nil {
		t.Fatalf("read generated PDF: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("expected output to start with %%PDF-, got %q", data[:min(len(data), 16)])
	}
}

func writeSolidPNG(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create test png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
}
