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
    const rawW = bitmap ? bitmap.width : fallbackImg!.naturalWidth;
    const rawH = bitmap ? bitmap.height : fallbackImg!.naturalHeight;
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
    ctx.drawImage(bitmap ?? fallbackImg!, 0, 0, targetW, targetH);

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
