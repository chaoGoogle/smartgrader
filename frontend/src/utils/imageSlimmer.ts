/**
 * 浏览器端上传前视觉无损瘦身工具（PRD v2.2 第 7.3 节）。
 * 自动修正 EXIF 方向，长边 > 2560px 时高质量等比缩至 2560px（≤ 2560px 保持原尺寸），
 * 优先编码为 WebP Q92（不支持时自动回退 JPEG Q90），并计算 SHA-256 哈希支持秒传去重。
 */

export interface SlimmedImageResult {
  file: File;
  mimeType: 'image/webp' | 'image/jpeg';
  width: number;
  height: number;
  resized: boolean;
  sha256: string;
  originalSize: number;
  slimmedSize: number;
  savedPercent: string;
}

const DEFAULT_MAX_LONG_EDGE = 2560;
const DEFAULT_WEBP_QUALITY = 0.92;
const DEFAULT_JPEG_QUALITY = 0.9;

let webpSupportedCache: boolean | null = null;

/** 检测当前浏览器 Canvas 是否原生支持 WebP 编码。 */
async function supportsWebpEncode(): Promise<boolean> {
  if (webpSupportedCache !== null) return webpSupportedCache;
  const probe = document.createElement('canvas');
  probe.width = 2;
  probe.height = 2;
  const blob = await new Promise<Blob | null>((resolve) =>
    probe.toBlob(resolve, 'image/webp', DEFAULT_WEBP_QUALITY),
  );
  probe.width = 0;
  probe.height = 0;
  webpSupportedCache = Boolean(blob && blob.type === 'image/webp');
  return webpSupportedCache;
}

/** 计算二进制数据的 SHA-256 小写十六进制摘要（用于去重秒传）。 */
async function computeSha256Hex(buffer: ArrayBuffer): Promise<string> {
  if (!globalThis.crypto?.subtle) {
    return `${buffer.byteLength}-${Date.now()}`;
  }
  const digest = await globalThis.crypto.subtle.digest('SHA-256', buffer);
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('');
}

/**
 * 解析 JPEG APP1 段中的 EXIF Orientation（tag 0x0112）。
 * 非 JPEG（无 SOI）/ 无 APP1 / 解析失败均返回 1（正常方向），仅在 HTMLImageElement 回退路径调用。
 */
export async function readExifOrientation(file: File): Promise<number> {
  try {
    const buf = await file.slice(0, 128 * 1024).arrayBuffer();
    const view = new DataView(buf);
    if (buf.byteLength < 4 || view.getUint16(0) !== 0xffd8) return 1; // 无 SOI 标记 → 非 JPEG
    let pos = 2;
    while (pos + 4 <= buf.byteLength) {
      const marker = view.getUint16(pos);
      if (marker === 0xffe1) {
        // APP1 段：跳过 "Exif\0\0" 前缀（FF E1 2B + 6B）定位 TIFF 头（II/MM）
        const tiff = pos + 10;
        if (tiff + 8 > buf.byteLength) return 1;
        const little = view.getUint16(tiff) === 0x4949; // II=小端；MM=大端
        if (view.getUint16(tiff + 2, little) !== 0x002a) return 1; // TIFF magic 42
        const ifd0 = tiff + view.getUint32(tiff + 4, little);
        if (ifd0 + 2 > buf.byteLength) return 1;
        const count = view.getUint16(ifd0, little);
        for (let i = 0; i < count; i += 1) {
          const entry = ifd0 + 2 + i * 12;
          if (entry + 12 > buf.byteLength) break;
          if (view.getUint16(entry, little) === 0x0112) {
            const orientation = view.getUint16(entry + 8, little);
            return orientation >= 1 && orientation <= 8 ? orientation : 1;
          }
        }
        return 1;
      }
      if (marker === 0xffda) break; // SOS：像素数据起始，之后不再有元数据段
      pos += 2 + view.getUint16(pos + 2); // 跳段：长度字段含自身 2 字节
    }
    return 1;
  } catch {
    return 1; // 解析失败按正常方向处理
  }
}

/** 对单张待上传作业照执行视觉无损瘦身与哈希计算。 */
export async function slimImageBeforeUpload(
  file: File,
  maxLongEdge = DEFAULT_MAX_LONG_EDGE,
): Promise<SlimmedImageResult> {
  const canUseWebp = await supportsWebpEncode();
  let bitmap: ImageBitmap | null = null;

  if (typeof globalThis.createImageBitmap === 'function') {
    try {
      bitmap = await globalThis.createImageBitmap(file, { imageOrientation: 'from-image' });
    } catch {
      bitmap = null;
    }
  }

  let fallbackImg: HTMLImageElement | null = null;
  if (!bitmap) {
    fallbackImg = await new Promise<HTMLImageElement>((resolve, reject) => {
      const url = URL.createObjectURL(file);
      const img = new Image();
      img.onload = () => {
        URL.revokeObjectURL(url);
        resolve(img);
      };
      img.onerror = () => {
        URL.revokeObjectURL(url);
        reject(new Error(`图片解码失败: ${file.name}`));
      };
      img.src = url;
    });
  }

  const canvas = document.createElement('canvas');
  try {
    // EXIF 方向：createImageBitmap 路径已按 from-image 旋正；回退路径手动解析并旋正，不依赖浏览器 drawImage 的 EXIF 行为
    const orientation = bitmap ? 1 : await readExifOrientation(file);
    const srcW = bitmap ? bitmap.width : fallbackImg!.naturalWidth;
    const srcH = bitmap ? bitmap.height : fallbackImg!.naturalHeight;
    const swapDims = orientation >= 5; // 方向 5–8 按宽高互换后的尺寸显示
    const rawW = swapDims ? srcH : srcW;
    const rawH = swapDims ? srcW : srcH;
    const longEdge = Math.max(rawW, rawH);
    const resized = longEdge > maxLongEdge;
    const scale = resized ? maxLongEdge / longEdge : 1;
    const targetW = resized ? Math.max(1, Math.round(rawW * scale)) : rawW;
    const targetH = resized ? Math.max(1, Math.round(rawH * scale)) : rawH;

    canvas.width = targetW;
    canvas.height = targetH;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('无法创建 Canvas 2D 上下文');

    if (!canUseWebp) {
      ctx.fillStyle = '#ffffff';
      ctx.fillRect(0, 0, targetW, targetH);
    }
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    const source: CanvasImageSource = bitmap ?? fallbackImg!;
    // 先把源图坐标缩放到画布尺寸，再施加方向变换，使任意 EXIF 方向都精确铺满画布
    ctx.scale(targetW / rawW, targetH / rawH);
    switch (orientation) {
      case 2: ctx.transform(-1, 0, 0, 1, srcW, 0); break; // 水平镜像
      case 3: ctx.transform(-1, 0, 0, -1, srcW, srcH); break; // 旋转 180°
      case 4: ctx.transform(1, 0, 0, -1, 0, srcH); break; // 垂直镜像
      case 5: ctx.transform(0, 1, 1, 0, 0, 0); break; // 转置（90° 顺旋 + 水平镜像）
      case 6: ctx.transform(0, 1, -1, 0, srcH, 0); break; // 顺时针旋转 90°
      case 7: ctx.transform(0, -1, -1, 0, srcH, srcW); break; // 横转置（90° 逆旋 + 水平镜像）
      case 8: ctx.transform(0, -1, 1, 0, 0, srcW); break; // 逆时针旋转 90°
      default: break; // 1 = 正常方向
    }
    ctx.drawImage(source, 0, 0);

    const mimeType: 'image/webp' | 'image/jpeg' = canUseWebp ? 'image/webp' : 'image/jpeg';
    const quality = canUseWebp ? DEFAULT_WEBP_QUALITY : DEFAULT_JPEG_QUALITY;
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, mimeType, quality));
    if (!blob) throw new Error('浏览器图片编码失败');

    const buf = await blob.arrayBuffer();
    const sha256 = await computeSha256Hex(buf);
    const baseName = file.name.replace(/\.[^.]+$/, '');
    const ext = mimeType === 'image/webp' ? '.webp' : '.jpg';
    const slimmedFile = new File([blob], `${baseName}${ext}`, { type: mimeType });
    const ratio = file.size > 0 ? Math.max(0, (file.size - slimmedFile.size) / file.size) : 0;

    return {
      file: slimmedFile,
      mimeType,
      width: targetW,
      height: targetH,
      resized,
      sha256,
      originalSize: file.size,
      slimmedSize: slimmedFile.size,
      savedPercent: `${(ratio * 100).toFixed(1)}%`,
    };
  } finally {
    bitmap?.close();
    canvas.width = 0;
    canvas.height = 0;
  }
}
