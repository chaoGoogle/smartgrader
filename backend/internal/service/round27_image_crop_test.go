package service

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestCropDiagramROIWithDims_NormalizedAndOutOfBounds(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "src.png")
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	f, err := os.Create(srcPath)
	if err != nil {
		t.Fatalf("create src png: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("encode src png: %v", err)
	}
	_ = f.Close()

	// 1. 即使传入 sourceWidth/sourceHeight > 0，[0,1] 归一化坐标仍应按实际图像尺寸映射
	outNorm := filepath.Join(dir, "norm.png")
	if _, err := cropDiagramROIWithDims(srcPath, []float64{0.25, 0.25, 0.75, 0.75}, 1200, 600, outNorm); err != nil {
		t.Fatalf("crop normalized bbox failed: %v", err)
	}
	normFile, err := os.Open(outNorm)
	if err != nil {
		t.Fatalf("open norm crop: %v", err)
	}
	defer normFile.Close()
	normImg, _, err := image.Decode(normFile)
	if err != nil {
		t.Fatalf("decode norm crop: %v", err)
	}
	// 期望主体约 200x100（加 padding 后 > 180x80），而非按 sourceWidth 缩成极小碎块或回退全图
	if normImg.Bounds().Dx() < 180 || normImg.Bounds().Dy() < 80 {
		t.Fatalf("normalized bbox scaled incorrectly with source dims: got %dx%d", normImg.Bounds().Dx(), normImg.Bounds().Dy())
	}

	// 2. 完全越界的负坐标框应判定无效并回退到中下部默认区域（约 360x100），而非被 padding 夹紧成边角小块
	outOOB := filepath.Join(dir, "oob.png")
	if _, err := cropDiagramROIWithDims(srcPath, []float64{-120, -120, -10, -10}, 400, 200, outOOB); err != nil {
		t.Fatalf("crop oob bbox failed: %v", err)
	}
	oobFile, err := os.Open(outOOB)
	if err != nil {
		t.Fatalf("open oob crop: %v", err)
	}
	defer oobFile.Close()
	oobImg, _, err := image.Decode(oobFile)
	if err != nil {
		t.Fatalf("decode oob crop: %v", err)
	}
	if oobImg.Bounds().Dx() < 300 || oobImg.Bounds().Dy() < 90 {
		t.Fatalf("expected fallback region (~360x100) for out-of-bounds negative bbox, got %dx%d", oobImg.Bounds().Dx(), oobImg.Bounds().Dy())
	}
}
