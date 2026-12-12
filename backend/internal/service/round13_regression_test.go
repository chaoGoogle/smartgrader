package service

import (
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"

	"smartgrader/backend/internal/db"
)

func TestCropDiagramROIHandlesNaNAndInvertedBBox(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "archive.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		_ = f.Close()
		t.Fatalf("encode jpeg: %v", err)
	}
	_ = f.Close()

	nanOut := filepath.Join(tmp, "nan_crop.jpg")
	if _, err := CropDiagramROI(archivePath, []float64{math.NaN(), 0.1, 0.9, 0.9}, nanOut); err != nil {
		t.Fatalf("CropDiagramROI with NaN failed: %v", err)
	}
	nf, err := os.Open(nanOut)
	if err != nil {
		t.Fatalf("open nan_crop: %v", err)
	}
	ncfg, _, err := image.DecodeConfig(nf)
	_ = nf.Close()
	if err != nil {
		t.Fatalf("decode nan_crop: %v", err)
	}
	if ncfg.Height >= 280 {
		t.Fatalf("expected fallback center-lower crop height < 280, got %dx%d", ncfg.Width, ncfg.Height)
	}

	invOut := filepath.Join(tmp, "inv_crop.jpg")
	if _, err := CropDiagramROI(archivePath, []float64{0.6, 0.7, 0.2, 0.3}, invOut); err != nil {
		t.Fatalf("CropDiagramROI with inverted bbox failed: %v", err)
	}
	invf, err := os.Open(invOut)
	if err != nil {
		t.Fatalf("open inv_crop: %v", err)
	}
	icfg, _, err := image.DecodeConfig(invf)
	_ = invf.Close()
	if err != nil {
		t.Fatalf("decode inv_crop: %v", err)
	}
	if icfg.Width >= 300 || icfg.Height >= 220 {
		t.Fatalf("expected normalized ROI smaller than full page, got %dx%d", icfg.Width, icfg.Height)
	}
}

func TestCleanupOrphanImagesConfinesAssetDeletionToAssetsDir(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer conn.Close()

	tmp := t.TempDir()
	storageDir := filepath.Join(tmp, "storage")
	if err := os.MkdirAll(filepath.Join(storageDir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	outsideFile := filepath.Join(tmp, "outside_secret.txt")
	if err := os.WriteFile(outsideFile, []byte("do not delete"), 0o644); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	res, err := conn.Exec(
		`INSERT INTO image_assets (
			sha256, original_filename, original_size_bytes, archive_size_bytes,
			width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json
		) VALUES ('deadbeef', 'bad.jpg', 10, 10, 10, 10, '../outside_secret.txt', '', '', '', '[]')`,
	)
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	assetID, _ := res.LastInsertId()

	CleanupOrphanImages(conn, storageDir, []int64{assetID}, nil)

	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("expected file outside storageDir/assets/ to remain untouched, stat err: %v", err)
	}
}
