package service

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func TestSplitQuestionTexts_SubQuestionPrefixBoundaryAndUnionBBox(t *testing.T) {
	// 1. 验证 Q3.1 不会误匹配 Q3.10 前缀，且 【3.1】20分 仍可正常匹配
	questions := []model.AssignmentQuestion{
		{QuestionNo: "3.1"},
		{QuestionNo: "3.10"},
	}
	text := "Q3.10 答案A\nQ3.1 答案B"
	slices := splitQuestionTexts(questions, nil, text)
	if len(slices) != 2 {
		t.Fatalf("期望 2 题，实际 %d", len(slices))
	}
	if !slices[0].Matched || !strings.Contains(slices[0].Text, "答案B") || strings.Contains(slices[0].Text, "答案A") {
		t.Fatalf("3.1 切分错误：%+v", slices[0])
	}
	if !slices[1].Matched || !strings.Contains(slices[1].Text, "答案A") || strings.Contains(slices[1].Text, "答案B") {
		t.Fatalf("3.10 切分错误：%+v", slices[1])
	}

	// 验证 【3.1】 后紧跟数字（如分值）仍可命中
	s, e, ok := findStrongQuestionMarker("【3.1】20分 答案内容", "3.1")
	if !ok || s != 0 || e <= 0 {
		t.Fatalf("期望【3.1】20分命中强锚点，实际 ok=%v s=%d e=%d", ok, s, e)
	}

	// 2. 验证多块题目的 BBox 合并了题号块与后续作答/图形块
	multiQuestions := []model.AssignmentQuestion{
		{QuestionNo: "1"},
		{QuestionNo: "2"},
	}
	blocks := []ParsingBlock{
		{BlockContent: "第 1 题", BlockBBox: []float64{80, 100, 240, 150}},
		{BlockContent: "第一题解答过程", BlockBBox: []float64{100, 180, 900, 420}},
		{BlockContent: "第 2 题", BlockBBox: []float64{80, 500, 240, 550}},
		{BlockContent: "第二题电路图绘制区", BlockBBox: []float64{120, 580, 1480, 1280}},
	}
	full := "第 1 题\n第一题解答过程\n第 2 题\n第二题电路图绘制区"
	out := splitQuestionTexts(multiQuestions, blocks, full)
	if len(out[1].BBox) != 4 {
		t.Fatalf("第 2 题缺少 BBox: %+v", out[1])
	}
	if out[1].BBox[0] != 80 || out[1].BBox[1] != 500 || out[1].BBox[2] != 1480 || out[1].BBox[3] != 1280 {
		t.Fatalf("第 2 题 BBox 应合并题号与图形块 [80,500,1480,1280]，实际 %v", out[1].BBox)
	}

	// 3. 单题多块同样合并全部块 BBox
	single := splitQuestionTexts([]model.AssignmentQuestion{{QuestionNo: "1"}}, blocks[:2], "第 1 题\n第一题解答过程")
	if len(single) != 1 || len(single[0].BBox) != 4 || single[0].BBox[2] != 900 || single[0].BBox[3] != 420 {
		t.Fatalf("单题多块 BBox 合并失败: %+v", single)
	}
}

func TestCropDiagramROIWithDims_ZeroAreaBBoxFallsBackToCenterLower(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "archive.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 1000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 200, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("编码测试底图失败: %v", err)
	}
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("写入测试底图失败: %v", err)
	}

	outPath := filepath.Join(dir, "zero_bbox_crop.jpg")
	if _, err := cropDiagramROIWithDims(archivePath, []float64{0, 0, 0, 0}, 1000, 1000, outPath); err != nil {
		t.Fatalf("零面积 bbox 裁切不应报错: %v", err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("读取裁切输出失败: %v", err)
	}
	cropped, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解码裁切输出失败: %v", err)
	}
	// 1000x1000 兜底中心下半区应为 900x500（而非加 padding 后的 16x16）
	if cropped.Bounds().Dx() < 800 || cropped.Bounds().Dy() < 400 {
		t.Fatalf("零面积 bbox 应回退至中心下半区，实际尺寸 %dx%d", cropped.Bounds().Dx(), cropped.Bounds().Dy())
	}
}

func TestGrantImageAssetOwner_ConcurrentCASPreservesAllOwners(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	defer conn.Close()
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("迁移测试库失败: %v", err)
	}

	res, err := conn.Exec(
		`INSERT INTO image_assets (
			sha256, original_filename, original_size_bytes, archive_size_bytes,
			width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json
		) VALUES ('deadbeef', 'a.jpg', 10, 10, 100, 100, 'a', 'o', 'p', 't', '[1]')`,
	)
	if err != nil {
		t.Fatalf("插入测试资产失败: %v", err)
	}
	assetID, _ := res.LastInsertId()

	const workers = 6
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		ownerID := int64(i + 2)
		wg.Add(1)
		go func(oid int64) {
			defer wg.Done()
			asset := &model.ImageAsset{ID: assetID, AllowedOwnerIDs: []int64{1}}
			if err := grantImageAssetOwner(conn, asset, oid); err != nil {
				errCh <- err
			}
		}(ownerID)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发追加图片归属失败: %v", err)
	}

	got, err := findImageAssetByID(conn, assetID)
	if err != nil || got == nil {
		t.Fatalf("查询图片资产失败: %v", err)
	}
	for id := int64(1); id <= workers+1; id++ {
		if !containsInt64(got.AllowedOwnerIDs, id) {
			t.Fatalf("并发 CAS 后丢失教师 ID %d，实际列表: %v", id, got.AllowedOwnerIDs)
		}
	}
}
