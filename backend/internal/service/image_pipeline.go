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
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
)

const (
	defaultMaxImagePixels = 40_000_000

	defaultArchiveMaxEdge = 2560
	defaultOCRMaxEdge     = 2048
	defaultPreviewMaxEdge = 1280
	defaultThumbMaxEdge   = 320

	archiveJPEGQuality = 90
	ocrJPEGQuality     = 90
	previewJPEGQuality = 88
	thumbJPEGQuality   = 88
)

// ImageIngestOptions controls image pixel limits and derived edge sizes during IngestImage.
type ImageIngestOptions struct {
	MaxImagePixels int
	ArchiveMaxEdge int
	OCRMaxEdge     int
	PreviewMaxEdge int
	ThumbMaxEdge   int
}

// ImageIngestOptionsFromConfig builds ImageIngestOptions from runtime Config with safe defaults.
func ImageIngestOptionsFromConfig(cfg *config.Config) ImageIngestOptions {
	opts := ImageIngestOptions{
		MaxImagePixels: defaultMaxImagePixels,
		ArchiveMaxEdge: defaultArchiveMaxEdge,
		OCRMaxEdge:     defaultOCRMaxEdge,
		PreviewMaxEdge: defaultPreviewMaxEdge,
		ThumbMaxEdge:   defaultThumbMaxEdge,
	}
	if cfg == nil {
		return opts
	}
	if cfg.MaxImagePixels > 0 {
		opts.MaxImagePixels = cfg.MaxImagePixels
	}
	if cfg.ImageArchiveMaxEdge > 0 {
		opts.ArchiveMaxEdge = cfg.ImageArchiveMaxEdge
	}
	if cfg.ImageOCRMaxEdge > 0 {
		opts.OCRMaxEdge = cfg.ImageOCRMaxEdge
	}
	if cfg.ImagePreviewMaxEdge > 0 {
		opts.PreviewMaxEdge = cfg.ImagePreviewMaxEdge
	}
	if cfg.ImageThumbMaxEdge > 0 {
		opts.ThumbMaxEdge = cfg.ImageThumbMaxEdge
	}
	return opts
}

// ResolveStoragePath resolves a stored asset/crop path (relative to storageDir, or legacy absolute path)
// into a concrete filesystem path.
func ResolveStoragePath(storageDir, storedPath string) string {
	p := strings.TrimSpace(storedPath)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if strings.TrimSpace(storageDir) == "" {
		storageDir = "./data/storage"
	}
	absStorage, err := filepath.Abs(storageDir)
	if err != nil {
		return filepath.Join(storageDir, filepath.FromSlash(p))
	}
	return filepath.Join(absStorage, filepath.FromSlash(p))
}

// NormalizeStorageRelPath converts an absolute or relative path inside storageDir into a
// portable slash-separated relative path for database persistence.
func NormalizeStorageRelPath(storageDir, targetPath string) string {
	p := strings.TrimSpace(targetPath)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		return filepath.ToSlash(filepath.Clean(p))
	}
	absStorage, err := filepath.Abs(storageDir)
	if err != nil {
		return filepath.ToSlash(filepath.Clean(p))
	}
	rel, err := filepath.Rel(absStorage, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(filepath.Clean(p))
	}
	return filepath.ToSlash(rel)
}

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

// flattenOnWhite 将可能含透明通道的图像（PNG/WebP/GIF）合成到纯白底色上，
// 防止转码 JPEG 时透明背景变纯黑导致手写黑字无法识别。
func flattenOnWhite(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// resizeLongEdge scales src proportionally so its longest edge is <= maxEdge (never upscales).
// highQuality=true uses CatmullRom to preserve thin handwritten strokes for archive/ocr/preview.
func resizeLongEdge(src image.Image, maxEdge int) image.Image {
	return resizeLongEdgeWithScaler(src, maxEdge, draw.CatmullRom)
}

func resizeLongEdgeWithScaler(src image.Image, maxEdge int, scaler draw.Interpolator) image.Image {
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
	scaler.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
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
	encErr := jpeg.Encode(f, flattenOnWhite(img), &jpeg.Options{Quality: quality})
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
	cfg, _, err := image.DecodeConfig(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("图片尺寸解析失败: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > defaultMaxImagePixels {
		return nil, 0, 0, fmt.Errorf("图片像素尺寸(%dx%d)超出安全上限", cfg.Width, cfg.Height)
	}
	orient := ReadJPEGExifOrientation(rawBytes)
	img, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, 0, 0, err
	}
	img = TransposeEXIF(img, orient)
	img = resizeLongEdge(img, maxSide)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flattenOnWhite(img), &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, err
	}
	b := img.Bounds()
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

// IngestImage validates, deduplicates (by SHA-256), EXIF-transposes, encodes 4 JPEG variants
// (archive/ocr/preview/thumb), and persists an ImageAsset record with portable relative paths.
func IngestImage(
	conn *sql.DB,
	ownerID int64,
	storageDir string,
	rawBytes []byte,
	originalFilename string,
	maxUploadBytes int64,
) (*model.ImageAsset, bool, error) {
	return IngestImageWithOptions(conn, ownerID, storageDir, rawBytes, originalFilename, maxUploadBytes, ImageIngestOptionsFromConfig(nil))
}

// ErrInvalidImageInput 标识客户端上传了非法/损坏/超限图片，供 HTTP 层准确区分 400 与服务端 500。
var ErrInvalidImageInput = errors.New("invalid image input")

// allDerivedFilesReady 确认去重复用的 4 档派生文件均存在且体积大于 0，避免单档缺失导致后续 OCR/裁图失败。
func allDerivedFilesReady(storageDir string, asset *model.ImageAsset) bool {
	if asset == nil {
		return false
	}
	paths := []string{asset.ArchivePath, asset.OCRPath, asset.PreviewPath, asset.ThumbPath}
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			return false
		}
		info, err := os.Stat(ResolveStoragePath(storageDir, p))
		if err != nil || info.IsDir() || info.Size() <= 0 {
			return false
		}
	}
	return true
}

// IngestImageWithOptions validates, deduplicates, EXIF-transposes, encodes 4 JPEG variants
// using the supplied ImageIngestOptions, and stores portable paths relative to storageDir.
func IngestImageWithOptions(
	conn *sql.DB,
	ownerID int64,
	storageDir string,
	rawBytes []byte,
	originalFilename string,
	maxUploadBytes int64,
	opts ImageIngestOptions,
) (*model.ImageAsset, bool, error) {
	if opts.MaxImagePixels <= 0 {
		opts.MaxImagePixels = defaultMaxImagePixels
	}
	if opts.ArchiveMaxEdge <= 0 {
		opts.ArchiveMaxEdge = defaultArchiveMaxEdge
	}
	if opts.OCRMaxEdge <= 0 {
		opts.OCRMaxEdge = defaultOCRMaxEdge
	}
	if opts.PreviewMaxEdge <= 0 {
		opts.PreviewMaxEdge = defaultPreviewMaxEdge
	}
	if opts.ThumbMaxEdge <= 0 {
		opts.ThumbMaxEdge = defaultThumbMaxEdge
	}

	if len(rawBytes) == 0 {
		return nil, false, fmt.Errorf("%w: 上传图片内容为空", ErrInvalidImageInput)
	}
	if maxUploadBytes > 0 && int64(len(rawBytes)) > maxUploadBytes {
		return nil, false, fmt.Errorf("%w: 图片体积 %d 字节超出上限 %d 字节", ErrInvalidImageInput, len(rawBytes), maxUploadBytes)
	}
	if !security.IsValidImageMagic(rawBytes) {
		return nil, false, fmt.Errorf("%w: 非法图片文件头（仅支持 JPEG/PNG/WebP/GIF 等常见图像格式）", ErrInvalidImageInput)
	}

	cfgImg, _, err := image.DecodeConfig(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, false, fmt.Errorf("%w: 图片文件已损坏或无法解析尺寸：%v", ErrInvalidImageInput, err)
	}
	if cfgImg.Width <= 0 || cfgImg.Height <= 0 || int64(cfgImg.Width)*int64(cfgImg.Height) > int64(opts.MaxImagePixels) {
		return nil, false, fmt.Errorf("%w: 图像总像素 %dx%d 超出安全上限 %d", ErrInvalidImageInput, cfgImg.Width, cfgImg.Height, opts.MaxImagePixels)
	}

	sha := ComputeSHA256(rawBytes)

	// Check for existing deduplicated asset in DB.
	existing, err := findImageAssetBySHA256(conn, sha)
	if err != nil {
		return nil, false, err
	}
	if existing != nil && allDerivedFilesReady(storageDir, existing) {
		if ownerID > 0 {
			if err := grantImageAssetOwner(conn, existing, ownerID); err != nil {
				return nil, false, err
			}
		}
		return existing, true, nil
	}

	// Decode full image and apply EXIF orientation.
	orient := ReadJPEGExifOrientation(rawBytes)
	decoded, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, false, fmt.Errorf("%w: 图片解码失败：%v", ErrInvalidImageInput, err)
	}
	normalized := TransposeEXIF(decoded, orient)

	absStorage, err := filepath.Abs(storageDir)
	if err != nil {
		return nil, false, fmt.Errorf("解析存储目录失败：%w", err)
	}
	relDir := filepath.ToSlash(filepath.Join("assets", sha[:2], sha))
	assetDir := filepath.Join(absStorage, "assets", sha[:2], sha)
	archiveAbs := filepath.Join(assetDir, "archive.jpg")
	ocrAbs := filepath.Join(assetDir, "ocr.jpg")
	previewAbs := filepath.Join(assetDir, "preview.jpg")
	thumbAbs := filepath.Join(assetDir, "thumb.jpg")

	archivePath := relDir + "/archive.jpg"
	ocrPath := relDir + "/ocr.jpg"
	previewPath := relDir + "/preview.jpg"
	thumbPath := relDir + "/thumb.jpg"

	// 各档位均直接从 normalized 原图单次缩放生成（避免 4 级链式重采样叠加模糊），
	// archive/ocr/preview 采用 CatmullRom 保留手写细笔画，thumb 采用 BiLinear。
	archiveImg := resizeLongEdgeWithScaler(normalized, opts.ArchiveMaxEdge, draw.CatmullRom)
	archiveSize, err := saveJPEGAtomic(archiveImg, archiveJPEGQuality, archiveAbs)
	if err != nil {
		return nil, false, fmt.Errorf("保存 archive 图失败：%w", err)
	}
	ab := archiveImg.Bounds()
	width, height := ab.Dx(), ab.Dy()

	ocrImg := resizeLongEdgeWithScaler(normalized, opts.OCRMaxEdge, draw.CatmullRom)
	if _, err := saveJPEGAtomic(ocrImg, ocrJPEGQuality, ocrAbs); err != nil {
		return nil, false, fmt.Errorf("保存 ocr 图失败：%w", err)
	}

	previewImg := resizeLongEdgeWithScaler(normalized, opts.PreviewMaxEdge, draw.CatmullRom)
	if _, err := saveJPEGAtomic(previewImg, previewJPEGQuality, previewAbs); err != nil {
		return nil, false, fmt.Errorf("保存 preview 图失败：%w", err)
	}

	thumbImg := resizeLongEdgeWithScaler(normalized, opts.ThumbMaxEdge, draw.BiLinear)
	if _, err := saveJPEGAtomic(thumbImg, thumbJPEGQuality, thumbAbs); err != nil {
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
		_, err := conn.Exec(
			`UPDATE image_assets SET archive_size_bytes=?, width=?, height=?, archive_path=?, ocr_path=?, preview_path=?, thumb_path=? WHERE id=?`,
			archiveSize, width, height, archivePath, ocrPath, previewPath, thumbPath, existing.ID,
		)
		if err != nil {
			return nil, false, fmt.Errorf("更新图片资产记录失败：%w", err)
		}
		if err := grantImageAssetOwner(conn, existing, ownerID); err != nil {
			return nil, false, fmt.Errorf("更新图片资产归属失败：%w", err)
		}
		return existing, false, nil
	}

	safeName := filepath.Base(strings.TrimSpace(originalFilename))
	if safeName == "" || safeName == "." || safeName == string(filepath.Separator) {
		safeName = "upload.jpg"
	}
	if r := []rune(safeName); len(r) > 120 {
		safeName = string(r[:120])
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
				if gErr := grantImageAssetOwner(conn, raced, ownerID); gErr != nil {
					return nil, false, fmt.Errorf("并发更新图片资产归属失败：%w", gErr)
				}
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

// grantImageAssetOwner 使用乐观锁 CAS 重试追加归属教师 ID，防止并发上传同一张图时后写覆盖先写。
func grantImageAssetOwner(conn *sql.DB, asset *model.ImageAsset, ownerID int64) error {
	if ownerID <= 0 {
		return nil
	}
	for attempt := 0; attempt < 8; attempt++ {
		var currentRaw string
		if err := conn.QueryRow(`SELECT allowed_owner_ids_json FROM image_assets WHERE id = ?`, asset.ID).Scan(&currentRaw); err != nil {
			return err
		}
		var owners []int64
		_ = json.Unmarshal([]byte(currentRaw), &owners)
		if containsInt64(owners, ownerID) {
			asset.AllowedOwnerIDs = owners
			return nil
		}
		owners = append(owners, ownerID)
		nextRaw, _ := json.Marshal(owners)
		res, err := conn.Exec(
			`UPDATE image_assets SET allowed_owner_ids_json = ? WHERE id = ? AND allowed_owner_ids_json = ?`,
			string(nextRaw), asset.ID, currentRaw,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			asset.AllowedOwnerIDs = owners
			return nil
		}
	}
	return fmt.Errorf("并发更新图片资产归属失败：asset_id=%d", asset.ID)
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

	validBBox := len(bbox) == 4
	if validBBox {
		for _, v := range bbox {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				validBBox = false
				break
			}
		}
	}
	if validBBox {
		bx1, by1, bx2, by2 := bbox[0], bbox[1], bbox[2], bbox[3]
		if bx1 > bx2 {
			bx1, bx2 = bx2, bx1
		}
		if by1 > by2 {
			by1, by2 = by2, by1
		}
		if bx2 <= bx1 || by2 <= by1 {
			validBBox = false
		} else {
			minCoord := math.Min(math.Min(bx1, by1), math.Min(bx2, by2))
			maxCoord := math.Max(math.Max(bx1, by1), math.Max(bx2, by2))
			sx, sy := 1.0, 1.0
			if minCoord >= 0 && maxCoord > 0 && maxCoord <= 1.001 {
				// 无论是否传入 sourceWidth/sourceHeight，[0,1] 归一化框都必须按实际图像尺寸映射
				sx = float64(aw)
				sy = float64(ah)
			} else if sourceWidth > 0 || sourceHeight > 0 {
				if sourceWidth > 0 {
					sx = float64(aw) / float64(sourceWidth)
				}
				if sourceHeight > 0 {
					sy = float64(ah) / float64(sourceHeight)
				}
			} else if minCoord >= 0 && maxCoord > 1.001 && maxCoord <= 1000.0 && (aw > 1000 || ah > 1000) {
				sx = float64(aw) / 1000.0
				sy = float64(ah) / 1000.0
			}
			rx1 := int(math.Round(bx1 * sx))
			ry1 := int(math.Round(by1 * sy))
			rx2 := int(math.Round(bx2 * sx))
			ry2 := int(math.Round(by2 * sy))
			// 必须在叠加 padding 之前确认映射后 BBox 为正面积且与原图存在有效交集，避免负坐标/越界框经 padding 与夹紧后裁出边角废片。
			if rx2 <= rx1 || ry2 <= ry1 || rx2 <= 0 || ry2 <= 0 || rx1 >= aw || ry1 >= ah {
				validBBox = false
			} else {
				x1 = rx1 - padding
				y1 = ry1 - padding
				x2 = rx2 + padding
				y2 = ry2 + padding
			}
		}
	}
	if !validBBox {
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

// CleanupOrphanImages deletes unreferenced image_assets rows (and their on-disk directories)
// as well as orphaned cropped diagram files under storageDir/crops/.
func CleanupOrphanImages(conn *sql.DB, storageDir string, candidateAssetIDs []int64, candidateCropPaths []string) int {
	if conn == nil {
		return 0
	}
	// 1. 在单个事务内原子扫描引用、检查多教师共享归属并删除孤儿 image_assets，提交后再删盘，消除 TOCTOU 竞态。
	removed := 0
	if len(candidateAssetIDs) > 0 {
		type assetDiskPaths struct {
			paths [4]string
		}
		var toDeleteDisk []assetDiskPaths
		if tx, err := conn.Begin(); err == nil {
			referenced := make(map[int64]bool)
			refsComplete := true
			if qRows, qErr := tx.Query(`SELECT reference_image_id FROM assignment_questions WHERE reference_image_id IS NOT NULL`); qErr == nil {
				for qRows.Next() {
					var id int64
					if qRows.Scan(&id) == nil && id > 0 {
						referenced[id] = true
					}
				}
				if qRows.Err() != nil {
					refsComplete = false
				}
				qRows.Close()
			} else {
				refsComplete = false
			}
			if refsComplete {
				if sRows, sErr := tx.Query(`SELECT page_image_ids_json FROM submissions`); sErr == nil {
					for sRows.Next() {
						var raw string
						if sRows.Scan(&raw) == nil {
							var ids []int64
							if json.Unmarshal([]byte(raw), &ids) == nil {
								for _, id := range ids {
									if id > 0 {
										referenced[id] = true
									}
								}
							}
						}
					}
					if sRows.Err() != nil {
						refsComplete = false
					}
					sRows.Close()
				} else {
					refsComplete = false
				}
			}
			if refsComplete {
				seenAsset := make(map[int64]bool, len(candidateAssetIDs))
				for _, assetID := range candidateAssetIDs {
					if assetID <= 0 || seenAsset[assetID] || referenced[assetID] {
						continue
					}
					seenAsset[assetID] = true
					var archivePath, ocrPath, previewPath, thumbPath, ownersRaw string
					qErr := tx.QueryRow(
						`SELECT archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json FROM image_assets WHERE id = ?`,
						assetID,
					).Scan(&archivePath, &ocrPath, &previewPath, &thumbPath, &ownersRaw)
					if qErr != nil {
						continue
					}
					// 若资产被多名教师通过 SHA-256 去重共享，避免因单一教师删除作业误删他人刚上传的资产
					var owners []int64
					if json.Unmarshal([]byte(ownersRaw), &owners) == nil && len(owners) > 1 {
						continue
					}
					if _, delErr := tx.Exec(`DELETE FROM image_assets WHERE id = ?`, assetID); delErr != nil {
						continue
					}
					toDeleteDisk = append(toDeleteDisk, assetDiskPaths{
						paths: [4]string{archivePath, ocrPath, previewPath, thumbPath},
					})
				}
			}
			if commitErr := tx.Commit(); commitErr == nil {
				removed += len(toDeleteDisk)
				for _, item := range toDeleteDisk {
					var assetDir string
					for _, p := range item.paths {
						if p == "" {
							continue
						}
						full := ResolveStoragePath(storageDir, p)
						if full == "" {
							continue
						}
						rel := NormalizeStorageRelPath(storageDir, full)
						if !strings.HasPrefix(rel, "assets/") {
							continue
						}
						_ = os.Remove(full)
						if assetDir == "" {
							assetDir = filepath.Dir(full)
						}
					}
					if assetDir != "" {
						dirRel := NormalizeStorageRelPath(storageDir, assetDir)
						if strings.HasPrefix(dirRel, "assets/") {
							_ = os.Remove(assetDir)
						}
					}
				}
			} else {
				_ = tx.Rollback()
			}
		}
	}

	// 2. Clean up orphaned crop files not referenced by any submission_question_grades row.
	if len(candidateCropPaths) > 0 {
		refCrops := make(map[string]bool)
		cropsComplete := false
		if cRows, err := conn.Query(`SELECT cropped_diagram_path FROM submission_question_grades WHERE cropped_diagram_path IS NOT NULL AND cropped_diagram_path != ''`); err == nil {
			cropsComplete = true
			for cRows.Next() {
				var p string
				if cRows.Scan(&p) == nil && p != "" {
					refCrops[ResolveStoragePath(storageDir, p)] = true
				}
			}
			if cRows.Err() != nil {
				cropsComplete = false
			}
			cRows.Close()
		}
		if cropsComplete {
			seenCrop := make(map[string]bool, len(candidateCropPaths))
			for _, cp := range candidateCropPaths {
				full := ResolveStoragePath(storageDir, cp)
				if full == "" || seenCrop[full] || refCrops[full] {
					continue
				}
				seenCrop[full] = true
				// Only remove files inside storageDir/crops/ so we never delete an asset's preview.jpg
				rel := NormalizeStorageRelPath(storageDir, full)
				if strings.HasPrefix(rel, "crops/") {
					if os.Remove(full) == nil {
						removed++
					}
				}
			}
		}
	}
	return removed
}
