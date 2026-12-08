package service

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
)

const (
	maxImagePixels = 40_000_000

	archiveMaxEdge = 2560
	ocrMaxEdge     = 2048
	previewMaxEdge = 1280
	thumbMaxEdge   = 320

	archiveJPEGQuality = 90
	ocrJPEGQuality     = 90
	previewJPEGQuality = 88
	thumbJPEGQuality   = 88
)

// ComputeSHA256 returns the lowercase hex SHA-256 digest of rawBytes.
func ComputeSHA256(rawBytes []byte) string {
	sum := sha256.Sum256(rawBytes)
	return hex.EncodeToString(sum[:])
}

// ReadJPEGExifOrientation reads the EXIF Orientation tag (0x0112) from JPEG APP1/TIFF IFD0.
// Supports both little-endian ("II") and big-endian ("MM") TIFF headers.
// Returns 1 if the data is not a JPEG or has no valid EXIF orientation tag (1..8).
func ReadJPEGExifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}

	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			break
		}
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++

		// Standalone markers without length.
		if marker == 0xD9 || marker == 0xDA { // EOI or SOS
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if pos+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			break
		}
		segData := data[pos+2 : pos+segLen]
		pos += segLen

		if marker == 0xE1 && len(segData) >= 14 && bytes.Equal(segData[:6], []byte("Exif\x00\x00")) {
			if orient := parseTIFFOrientation(segData[6:]); orient >= 1 && orient <= 8 {
				return orient
			}
		}
	}
	return 1
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	if tiff[0] == 'I' && tiff[1] == 'I' {
		bo = binary.LittleEndian
	} else if tiff[0] == 'M' && tiff[1] == 'M' {
		bo = binary.BigEndian
	} else {
		return 1
	}

	if bo.Uint16(tiff[2:4]) != 0x002A {
		return 1
	}
	ifdOffset := int(bo.Uint32(tiff[4:8]))
	if ifdOffset < 8 || ifdOffset+2 > len(tiff) {
		return 1
	}

	numEntries := int(bo.Uint16(tiff[ifdOffset : ifdOffset+2]))
	entryBase := ifdOffset + 2
	for i := 0; i < numEntries; i++ {
		off := entryBase + i*12
		if off+12 > len(tiff) {
			break
		}
		tag := bo.Uint16(tiff[off : off+2])
		if tag != 0x0112 {
			continue
		}
		fieldType := bo.Uint16(tiff[off+2 : off+4])
		count := bo.Uint32(tiff[off+4 : off+8])
		if fieldType == 3 && count >= 1 { // SHORT
			val := int(bo.Uint16(tiff[off+8 : off+10]))
			if val >= 1 && val <= 8 {
				return val
			}
		} else if fieldType == 4 && count >= 1 { // LONG (tolerant fallback)
			val := int(bo.Uint32(tiff[off+8 : off+12]))
			if val >= 1 && val <= 8 {
				return val
			}
		}
	}
	return 1
}

// TransposeEXIF applies the EXIF orientation transform (1..8) to src and returns a normalized RGBA image.
func TransposeEXIF(src image.Image, orientation int) image.Image {
	b := src.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}

	if orientation <= 1 || orientation > 8 {
		if rgba, ok := src.(*image.RGBA); ok && b.Min.X == 0 && b.Min.Y == 0 {
			return rgba
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Copy(dst, image.Point{}, src, b, draw.Src, nil)
		return dst
	}

	// Normalize source to *image.RGBA with origin (0,0) for fast pixel access.
	srcRGBA := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Copy(srcRGBA, image.Point{}, src, b, draw.Src, nil)

	var dst *image.RGBA
	switch orientation {
	case 2: // Flip horizontal
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, w-1-x, y, srcRGBA, x, y)
			}
		}
	case 3: // Rotate 180
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, w-1-x, h-1-y, srcRGBA, x, y)
			}
		}
	case 4: // Flip vertical
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, x, h-1-y, srcRGBA, x, y)
			}
		}
	case 5: // Transpose (mirror horizontal + rotate 270 CW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, y, x, srcRGBA, x, y)
			}
		}
	case 6: // Rotate 90 CW
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, h-1-y, x, srcRGBA, x, y)
			}
		}
	case 7: // Transverse (mirror horizontal + rotate 90 CW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, h-1-y, w-1-x, srcRGBA, x, y)
			}
		}
	case 8: // Rotate 270 CW (90 CCW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				copyPixel(dst, y, w-1-x, srcRGBA, x, y)
			}
		}
	default:
		return srcRGBA
	}
	return dst
}

func copyPixel(dst *image.RGBA, dx, dy int, src *image.RGBA, sx, sy int) {
	di := dst.PixOffset(dx, dy)
	si := src.PixOffset(sx, sy)
	dst.Pix[di+0] = src.Pix[si+0]
	dst.Pix[di+1] = src.Pix[si+1]
	dst.Pix[di+2] = src.Pix[si+2]
	dst.Pix[di+3] = src.Pix[si+3]
}

// resizeLongEdge scales src proportionally so its longest edge is <= maxEdge (never upscales).
func resizeLongEdge(src image.Image, maxEdge int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	longEdge := w
	if h > longEdge {
		longEdge = h
	}
	if maxEdge <= 0 || longEdge <= maxEdge {
		return src
	}
	scale := float64(maxEdge) / float64(longEdge)
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

// atomicRename replaces dest with tmp, retrying briefly on Windows permission errors.
func atomicRename(tmpPath, destPath string) error {
	const attempts = 6
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(tmpPath, destPath); err == nil {
			return nil
		} else {
			lastErr = err
			// On Windows, os.Rename may fail if destination exists or is momentarily locked.
			_ = os.Remove(destPath)
			if err2 := os.Rename(tmpPath, destPath); err2 == nil {
				return nil
			} else {
				lastErr = err2
			}
		}
		time.Sleep(time.Duration(4*(i+1)) * time.Millisecond)
	}
	return lastErr
}

// readFileRetry reads a file with brief Windows retry on transient permission errors.
func readFileRetry(path string) ([]byte, error) {
	const attempts = 8
	var lastErr error
	for i := 0; i < attempts; i++ {
		b, err := os.ReadFile(path)
		if err == nil {
			return b, nil
		}
		lastErr = err
		if !os.IsPermission(err) {
			return nil, err
		}
		time.Sleep(time.Duration(3*(i+1)) * time.Millisecond)
	}
	return nil, lastErr
}

func saveJPEGAtomic(img image.Image, quality int, destPath string) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, fmt.Errorf("create image dir: %w", err)
	}
	tmpPath := fmt.Sprintf("%s.%s.tmp", destPath, uuid.New().String())
	f, err := os.Create(tmpPath)
	if err != nil {
		return 0, fmt.Errorf("create temp jpeg: %w", err)
	}
	encErr := jpeg.Encode(f, img, &jpeg.Options{Quality: quality})
	closeErr := f.Close()
	if encErr != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("encode jpeg: %w", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("close temp jpeg: %w", closeErr)
	}
	if err := atomicRename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("atomic rename jpeg: %w", err)
	}
	st, err := os.Stat(destPath)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// PrepareVisionJPEG EXIF-transposes rawBytes, scales long edge to <= maxSide, and encodes as JPEG.
func PrepareVisionJPEG(rawBytes []byte, maxSide int, quality int) ([]byte, int, int, error) {
	orient := ReadJPEGExifOrientation(rawBytes)
	img, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, 0, 0, err
	}
	img = TransposeEXIF(img, orient)
	img = resizeLongEdge(img, maxSide)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, err
	}
	b := img.Bounds()
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

// IngestImage validates, deduplicates (by SHA-256), EXIF-transposes, encodes 4 JPEG variants
// (archive/ocr/preview/thumb), and persists an ImageAsset record.
func IngestImage(
	conn *sql.DB,
	ownerID int64,
	storageDir string,
	rawBytes []byte,
	originalFilename string,
	maxUploadBytes int64,
) (*model.ImageAsset, bool, error) {
	if len(rawBytes) == 0 {
		return nil, false, errors.New("上传图片内容为空")
	}
	if maxUploadBytes > 0 && int64(len(rawBytes)) > maxUploadBytes {
		return nil, false, fmt.Errorf("图片体积 %d 字节超出上限 %d 字节", len(rawBytes), maxUploadBytes)
	}
	if !security.IsValidImageMagic(rawBytes) {
		return nil, false, errors.New("非法图片文件头（仅支持 JPEG/PNG/WebP/GIF 等常见图像格式）")
	}

	cfgImg, _, err := image.DecodeConfig(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, false, fmt.Errorf("图片文件已损坏或无法解析尺寸：%w", err)
	}
	if cfgImg.Width <= 0 || cfgImg.Height <= 0 || int64(cfgImg.Width)*int64(cfgImg.Height) > maxImagePixels {
		return nil, false, fmt.Errorf("图像总像素 %dx%d 超出安全上限 %d", cfgImg.Width, cfgImg.Height, maxImagePixels)
	}

	sha := ComputeSHA256(rawBytes)

	// Check for existing deduplicated asset in DB.
	existing, err := findImageAssetBySHA256(conn, sha)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		if existing.PreviewPath != "" {
			if _, statErr := os.Stat(existing.PreviewPath); statErr == nil {
				if ownerID > 0 {
					if err := grantImageAssetOwner(conn, existing, ownerID); err != nil {
						return nil, false, err
					}
				}
				return existing, true, nil
			}
		}
	}

	// Decode full image and apply EXIF orientation.
	orient := ReadJPEGExifOrientation(rawBytes)
	decoded, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, false, fmt.Errorf("图片解码失败：%w", err)
	}
	normalized := TransposeEXIF(decoded, orient)

	absStorage, err := filepath.Abs(storageDir)
	if err != nil {
		return nil, false, fmt.Errorf("解析存储目录失败：%w", err)
	}
	assetDir := filepath.Join(absStorage, "assets", sha[:2], sha)
	archivePath := filepath.Join(assetDir, "archive.jpg")
	ocrPath := filepath.Join(assetDir, "ocr.jpg")
	previewPath := filepath.Join(assetDir, "preview.jpg")
	thumbPath := filepath.Join(assetDir, "thumb.jpg")

	archiveImg := resizeLongEdge(normalized, archiveMaxEdge)
	archiveSize, err := saveJPEGAtomic(archiveImg, archiveJPEGQuality, archivePath)
	if err != nil {
		return nil, false, fmt.Errorf("保存 archive 图失败：%w", err)
	}
	ab := archiveImg.Bounds()
	width, height := ab.Dx(), ab.Dy()

	ocrImg := resizeLongEdge(archiveImg, ocrMaxEdge)
	if _, err := saveJPEGAtomic(ocrImg, ocrJPEGQuality, ocrPath); err != nil {
		return nil, false, fmt.Errorf("保存 ocr 图失败：%w", err)
	}

	previewImg := resizeLongEdge(ocrImg, previewMaxEdge)
	if _, err := saveJPEGAtomic(previewImg, previewJPEGQuality, previewPath); err != nil {
		return nil, false, fmt.Errorf("保存 preview 图失败：%w", err)
	}

	thumbImg := resizeLongEdge(previewImg, thumbMaxEdge)
	if _, err := saveJPEGAtomic(thumbImg, thumbJPEGQuality, thumbPath); err != nil {
		return nil, false, fmt.Errorf("保存 thumb 图失败：%w", err)
	}

	// If DB row existed but disk file was missing, refresh metadata and return.
	if existing != nil {
		existing.ArchiveSizeBytes = archiveSize
		existing.Width = width
		existing.Height = height
		existing.ArchivePath = archivePath
		existing.OCRPath = ocrPath
		existing.PreviewPath = previewPath
		existing.ThumbPath = thumbPath
		if ownerID > 0 && !containsInt64(existing.AllowedOwnerIDs, ownerID) {
			existing.AllowedOwnerIDs = append(existing.AllowedOwnerIDs, ownerID)
		}
		ownersJSON, _ := json.Marshal(existing.AllowedOwnerIDs)
		_, err := conn.Exec(
			`UPDATE image_assets SET archive_size_bytes=?, width=?, height=?, archive_path=?, ocr_path=?, preview_path=?, thumb_path=?, allowed_owner_ids_json=? WHERE id=?`,
			archiveSize, width, height, archivePath, ocrPath, previewPath, thumbPath, string(ownersJSON), existing.ID,
		)
		if err != nil {
			return nil, false, fmt.Errorf("更新图片资产记录失败：%w", err)
		}
		return existing, false, nil
	}

	safeName := filepath.Base(strings.TrimSpace(originalFilename))
	if safeName == "" || safeName == "." || safeName == string(filepath.Separator) {
		safeName = "upload.jpg"
	}
	if len(safeName) > 255 {
		safeName = safeName[:255]
	}

	owners := make([]int64, 0, 1)
	if ownerID > 0 {
		owners = append(owners, ownerID)
	}
	ownersJSON, _ := json.Marshal(owners)

	res, err := conn.Exec(
		`INSERT INTO image_assets (
			sha256, original_filename, original_size_bytes, archive_size_bytes,
			width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		sha, safeName, int64(len(rawBytes)), archiveSize,
		width, height, archivePath, ocrPath, previewPath, thumbPath, string(ownersJSON),
	)
	if err != nil {
		// Handle race condition where another goroutine inserted the same sha256 concurrently.
		if raced, rErr := findImageAssetBySHA256(conn, sha); rErr == nil && raced != nil {
			if ownerID > 0 {
				_ = grantImageAssetOwner(conn, raced, ownerID)
			}
			return raced, true, nil
		}
		return nil, false, fmt.Errorf("写入图片资产记录失败：%w", err)
	}

	id, _ := res.LastInsertId()
	asset := &model.ImageAsset{
		ID:                id,
		SHA256:            sha,
		OriginalFilename:  safeName,
		OriginalSizeBytes: int64(len(rawBytes)),
		ArchiveSizeBytes:  archiveSize,
		Width:             width,
		Height:            height,
		ArchivePath:       archivePath,
		OCRPath:           ocrPath,
		PreviewPath:       previewPath,
		ThumbPath:         thumbPath,
		AllowedOwnerIDs:   owners,
		CreatedAt:         time.Now().UTC(),
	}
	return asset, false, nil
}

func findImageAssetBySHA256(conn *sql.DB, sha string) (*model.ImageAsset, error) {
	row := conn.QueryRow(
		`SELECT id, sha256, original_filename, original_size_bytes, archive_size_bytes,
		        width, height, archive_path, ocr_path, preview_path, thumb_path,
		        allowed_owner_ids_json, created_at
		   FROM image_assets WHERE sha256 = ?`,
		sha,
	)
	return scanImageAsset(row)
}

func findImageAssetByID(conn *sql.DB, id int64) (*model.ImageAsset, error) {
	row := conn.QueryRow(
		`SELECT id, sha256, original_filename, original_size_bytes, archive_size_bytes,
		        width, height, archive_path, ocr_path, preview_path, thumb_path,
		        allowed_owner_ids_json, created_at
		   FROM image_assets WHERE id = ?`,
		id,
	)
	return scanImageAsset(row)
}

func scanImageAsset(row *sql.Row) (*model.ImageAsset, error) {
	var a model.ImageAsset
	var ownersRaw string
	var createdRaw any
	err := row.Scan(
		&a.ID, &a.SHA256, &a.OriginalFilename, &a.OriginalSizeBytes, &a.ArchiveSizeBytes,
		&a.Width, &a.Height, &a.ArchivePath, &a.OCRPath, &a.PreviewPath, &a.ThumbPath,
		&ownersRaw, &createdRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询图片资产失败：%w", err)
	}
	_ = json.Unmarshal([]byte(ownersRaw), &a.AllowedOwnerIDs)
	if a.AllowedOwnerIDs == nil {
		a.AllowedOwnerIDs = []int64{}
	}
	a.CreatedAt = parseSQLiteTime(createdRaw)
	return &a, nil
}

func grantImageAssetOwner(conn *sql.DB, asset *model.ImageAsset, ownerID int64) error {
	if ownerID <= 0 || containsInt64(asset.AllowedOwnerIDs, ownerID) {
		return nil
	}
	asset.AllowedOwnerIDs = append(asset.AllowedOwnerIDs, ownerID)
	raw, _ := json.Marshal(asset.AllowedOwnerIDs)
	_, err := conn.Exec(`UPDATE image_assets SET allowed_owner_ids_json = ? WHERE id = ?`, string(raw), asset.ID)
	return err
}

func containsInt64(list []int64, target int64) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func parseSQLiteTime(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02 15:04:05.999999999-07:00",
			"2006-01-02 15:04:05",
		} {
			if parsed, err := time.Parse(layout, t); err == nil {
				return parsed
			}
		}
	case []byte:
		return parseSQLiteTime(string(t))
	}
	return time.Time{}
}

// CropDiagramROI crops a region of interest [x1, y1, x2, y2] from archivePath and writes it atomically to outPath.
// If bbox is empty or invalid, it falls back to the center-lower region of the page.
func CropDiagramROI(archivePath string, bbox []float64, outPath string) (string, error) {
	return cropDiagramROIWithDims(archivePath, bbox, 0, 0, outPath)
}

func cropDiagramROIWithDims(archivePath string, bbox []float64, sourceWidth, sourceHeight int, outPath string) (string, error) {
	raw, err := readFileRetry(archivePath)
	if err != nil {
		return "", fmt.Errorf("读取归档底图失败：%w", err)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("解码归档底图失败：%w", err)
	}

	b := src.Bounds()
	aw, ah := b.Dx(), b.Dy()
	if aw <= 0 || ah <= 0 {
		return "", errors.New("归档底图尺寸无效")
	}

	const padding = 16
	var x1, y1, x2, y2 int

	if len(bbox) == 4 {
		sx, sy := 1.0, 1.0
		if sourceWidth > 0 {
			sx = float64(aw) / float64(sourceWidth)
		}
		if sourceHeight > 0 {
			sy = float64(ah) / float64(sourceHeight)
		}
		x1 = int(math.Round(bbox[0]*sx)) - padding
		y1 = int(math.Round(bbox[1]*sy)) - padding
		x2 = int(math.Round(bbox[2]*sx)) + padding
		y2 = int(math.Round(bbox[3]*sy)) + padding
	} else {
		// Fallback: center-lower region where L3 circuit drawings typically appear.
		x1 = int(math.Round(float64(aw) * 0.05))
		y1 = int(math.Round(float64(ah) * 0.45))
		x2 = int(math.Round(float64(aw) * 0.95))
		y2 = int(math.Round(float64(ah) * 0.95))
	}

	// Clamp to image bounds.
	if x1 < 0 {
		x1 = 0
	}
	if y1 < 0 {
		y1 = 0
	}
	if x2 > aw {
		x2 = aw
	}
	if y2 > ah {
		y2 = ah
	}
	if x2 <= x1 || y2 <= y1 {
		x1, y1, x2, y2 = 0, 0, aw, ah
	}

	cropRect := image.Rect(0, 0, x2-x1, y2-y1)
	cropped := image.NewRGBA(cropRect)
	draw.Copy(cropped, image.Point{}, src, image.Rect(b.Min.X+x1, b.Min.Y+y1, b.Min.X+x2, b.Min.Y+y2), draw.Src, nil)

	if _, err := saveJPEGAtomic(cropped, 90, outPath); err != nil {
		return "", fmt.Errorf("保存裁切 ROI 图失败：%w", err)
	}
	return outPath, nil
}
