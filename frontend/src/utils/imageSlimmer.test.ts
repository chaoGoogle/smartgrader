/**
 * imageSlimmer 单元测试（PRD v2.2 §7.3 上传前瘦身）。
 * - readExifOrientation：合成 JPEG File（SOI + APP1 + TIFF II/MM 小端大端）覆盖
 *   8 个方向、非 JPEG（无 SOI）/ 无 APP1 / 无 0x0112 tag / 越界截断 / 解析异常回退；
 * - slimImageBeforeUpload：stub createImageBitmap / Image / crypto，
 *   vi.spyOn 捕获 canvas 2D 桩方法，验证长边 >2560 缩放、≤2560 不放大、
 *   方向变换矩阵、WebP Q92 与 JPEG Q90 回退、SHA-256 及返回结构。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readExifOrientation } from './imageSlimmer';
import type { SlimmedImageResult } from './imageSlimmer';

/** 重置模块缓存后重新加载，规避模块级 webpSupportedCache 跨用例串扰。 */
async function freshSlimmer() {
  vi.resetModules();
  return import('./imageSlimmer');
}

interface JpegOpts {
  /** true=II 小端（默认），false=MM 大端 */
  little?: boolean;
  /** IFD0 首个条目标签，默认 0x0112（方向） */
  tag?: number;
  /** 方向条目值（1–8） */
  orientation?: number;
  /** IFD0 条目数，默认 1 */
  count?: number;
  /** 截断到指定字节数（模拟越界） */
  truncateTo?: number;
}

/**
 * 合成带 APP1/EXIF 的 JPEG File：
 * FF D8 | FF E1 + len(2B) + "Exif\0\0" + TIFF 头(8B) + count(2B) + 条目(12B) | FF D9
 * 代码以 `tiff = pos + 10` 定位 TIFF 头（长度字段 2B + Exif 前缀 6B + 标记 2B）。
 */
function buildJpeg(opts: JpegOpts = {}): File {
  const { little = true, tag = 0x0112, orientation = 3, count = 1, truncateTo } = opts;
  const u16 = (v: number) => (little ? [v & 0xff, v >> 8] : [v >> 8, v & 0xff]);
  const u32 = (v: number) =>
    little
      ? [v & 0xff, (v >> 8) & 0xff, (v >> 16) & 0xff, (v >>> 24) & 0xff]
      : [v >>> 24, (v >> 16) & 0xff, (v >> 8) & 0xff, v & 0xff];
  const tiff: number[] = [
    ...(little ? [0x49, 0x49] : [0x4d, 0x4d]), // II / MM 字节序标记
    ...u16(0x002a), // TIFF magic 42
    ...u32(8), // IFD0 相对 TIFF 头的偏移 = 8
    ...u16(count),
  ];
  if (count > 0) {
    tiff.push(...u16(tag), ...u16(3), ...u32(1), ...u16(orientation)); // SHORT 类型、1 个值
  }
  const segLen = 2 + 6 + tiff.length; // APP1 长度字段含自身 2 字节
  const bytes: number[] = [
    0xff, 0xd8, // SOI
    0xff, 0xe1, (segLen >> 8) & 0xff, segLen & 0xff,
    0x45, 0x78, 0x69, 0x66, 0x00, 0x00, // "Exif\0\0"
    ...tiff,
    0xff, 0xd9, // EOI
  ];
  const final = truncateTo !== undefined ? bytes.slice(0, truncateTo) : bytes;
  return new File([new Uint8Array(final)], 'exif.jpg', { type: 'image/jpeg' });
}

describe('readExifOrientation', () => {
  it('解析 II 小端 APP1 的全部 8 个方向值', async () => {
    for (const o of [1, 2, 3, 4, 5, 6, 7, 8]) {
      expect(await readExifOrientation(buildJpeg({ orientation: o }))).toBe(o);
    }
  });

  it('解析 MM 大端 APP1（字节序翻转）', async () => {
    expect(await readExifOrientation(buildJpeg({ orientation: 6, little: false }))).toBe(6);
    expect(await readExifOrientation(buildJpeg({ orientation: 8, little: false }))).toBe(8);
  });

  it('方向值越界（0 / 9）回退 1', async () => {
    expect(await readExifOrientation(buildJpeg({ orientation: 9 }))).toBe(1);
    expect(await readExifOrientation(buildJpeg({ orientation: 0 }))).toBe(1);
  });

  it('非 JPEG（无 SOI 标记）返回 1', async () => {
    const png = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])], 'a.png');
    expect(await readExifOrientation(png)).toBe(1);
  });

  it('JPEG 无 APP1 段（仅 SOI+EOI）返回 1', async () => {
    const f = new File([new Uint8Array([0xff, 0xd8, 0xff, 0xd9])], 'e.jpg');
    expect(await readExifOrientation(f)).toBe(1);
  });

  it('APP1 内无 0x0112 方向 tag 返回 1', async () => {
    expect(await readExifOrientation(buildJpeg({ tag: 0x010f, orientation: 6 }))).toBe(1);
  });

  it('IFD0 条目数为 0 返回 1', async () => {
    expect(await readExifOrientation(buildJpeg({ count: 0 }))).toBe(1);
  });

  it('TIFF 头越界截断（tiff+8 超缓冲）返回 1', async () => {
    expect(await readExifOrientation(buildJpeg({ truncateTo: 18 }))).toBe(1);
  });

  it('IFD0 条目越界截断（entry+12 超缓冲）返回 1', async () => {
    expect(await readExifOrientation(buildJpeg({ truncateTo: 26 }))).toBe(1);
  });

  it('file.arrayBuffer 读取异常时 catch 回退 1', async () => {
    const spy = vi
      .spyOn(Blob.prototype, 'arrayBuffer')
      .mockRejectedValueOnce(new Error('读取失败'));
    expect(await readExifOrientation(buildJpeg({ orientation: 5 }))).toBe(1);
    spy.mockRestore();
  });
});

/** 2048 字节的假照片文件（size 可控，用于体积/百分比断言）。 */
function makePhotoFile(size = 2048, name = 'photo.jpg'): File {
  return new File([new Uint8Array(size)], name, { type: 'image/jpeg' });
}

/** 假 ImageBitmap：记录 close 调用。 */
function fakeBitmap(w: number, h: number) {
  return { width: w, height: h, close: vi.fn() };
}

/**
 * 捕获 canvas.getContext('2d') 返回的桩上下文：
 * 记录 scale/transform/drawImage/fillRect 调用与 fillStyle 赋值。
 */
function captureCtxs() {
  const ctxs: Array<{
    scale: ReturnType<typeof vi.fn>;
    transform: ReturnType<typeof vi.fn>;
    drawImage: ReturnType<typeof vi.fn>;
    fillRect: ReturnType<typeof vi.fn>;
    fillStyle: string;
  }> = [];
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(() => {
    const ctx = {
      scale: vi.fn(),
      transform: vi.fn(),
      drawImage: vi.fn(),
      fillRect: vi.fn(),
      fillStyle: '',
    };
    ctxs.push(ctx);
    return ctx as unknown as CanvasRenderingContext2D;
  });
  return ctxs;
}

/**
 * 桩 HTMLCanvasElement.toBlob：第 1 次调用为 WebP 支持探测
 * （probeType 决定探测结果，默认返回 image/webp → 支持），第 2 次为正式编码
 * （mainNull=true 时返回 null 模拟编码失败）。
 */
function mockToBlob(opts: { probeType?: string; mainNull?: boolean } = {}) {
  const calls: Array<{ type?: string; quality?: number }> = [];
  vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation(((
    cb: BlobCallback,
    type?: string,
    quality?: number,
  ) => {
    calls.push({ type, quality });
    if (calls.length === 1) {
      cb(
        opts.probeType === undefined
          ? new Blob([new Uint8Array(2)], { type: 'image/webp' })
          : opts.probeType
            ? new Blob([new Uint8Array(2)], { type: opts.probeType })
            : null,
      );
    } else {
      cb(opts.mainNull ? null : new Blob([new Uint8Array(512)], { type: type ?? 'image/jpeg' }));
    }
  }) as unknown as typeof HTMLCanvasElement.prototype.toBlob);
  return calls;
}

/** 假 HTMLImageElement：naturalWidth/Height 可控，src 赋值后微任务触发 onload。 */
function fakeImageClass(nw: number, nh: number) {
  return class {
    naturalWidth = nw;
    naturalHeight = nh;
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    set src(_value: string) {
      Promise.resolve().then(() => this.onload?.());
    }
  };
}

/**
 * 假 crypto.subtle：jsdom 的 Blob.arrayBuffer() 返回 jsdom realm 的 ArrayBuffer，
 * node:crypto 的 webcrypto 对其 instanceof 校验失败；改用固定摘要桩（32×0xab）
 * 仍覆盖「digest → 十六进制拼接」的映射逻辑。
 */
function stubSubtleCrypto() {
  vi.stubGlobal('crypto', {
    subtle: {
      digest: async () => new Uint8Array(32).fill(0xab).buffer as ArrayBuffer,
    },
  });
}

describe('slimImageBeforeUpload', () => {
  beforeEach(() => {
    stubSubtleCrypto();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('WebP 支持 + createImageBitmap 成功：长边 3000 缩至 2560，验证缩放/绘制/Q92 与返回结构', async () => {
    const ctxs = captureCtxs();
    const toBlobCalls = mockToBlob();
    const bitmap = fakeBitmap(3000, 1500);
    const cIB = vi.fn().mockResolvedValue(bitmap);
    vi.stubGlobal('createImageBitmap', cIB);

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result: SlimmedImageResult = await slim(makePhotoFile());

    expect(cIB).toHaveBeenCalledWith(expect.any(File), { imageOrientation: 'from-image' });
    expect(bitmap.close).toHaveBeenCalled();
    const ctx = ctxs[0];
    expect(ctx.fillStyle).toBe('#ffffff');
    expect(ctx.fillRect).toHaveBeenCalledWith(0, 0, 2560, 1280);
    expect(ctx.transform).not.toHaveBeenCalled(); // 不再二次施加 EXIF 旋转
    expect(ctx.drawImage).toHaveBeenCalledWith(bitmap, 0, 0, 2560, 1280);
    // 第 1 次为探测调用（image/webp, 0.92），第 2 次为正式编码
    expect(toBlobCalls[0]).toEqual({ type: 'image/webp', quality: 0.92 });
    expect(toBlobCalls[1]).toEqual({ type: 'image/webp', quality: 0.92 });
    expect(result.mimeType).toBe('image/webp');
    expect(result.resized).toBe(true);
    expect(result.width).toBe(2560);
    expect(result.height).toBe(1280);
    expect(result.file.name).toBe('photo.webp');
    expect(result.originalSize).toBe(2048);
    expect(result.slimmedSize).toBe(512);
    expect(result.savedPercent).toBe('75.0%');
    expect(result.sha256).toMatch(/^[0-9a-f]{64}$/);
  });

  it('长边 ≤ 2560 不放大：1000×500 保持原尺寸绘制并铺白底', async () => {
    const ctxs = captureCtxs();
    mockToBlob();
    const bitmap = fakeBitmap(1000, 500);
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(bitmap));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(makePhotoFile());

    expect(ctxs[0].fillStyle).toBe('#ffffff');
    expect(ctxs[0].fillRect).toHaveBeenCalledWith(0, 0, 1000, 500);
    expect(ctxs[0].drawImage).toHaveBeenCalledWith(bitmap, 0, 0, 1000, 500);
    expect(result.resized).toBe(false);
    expect(result.width).toBe(1000);
    expect(result.height).toBe(500);
    expect(result.mimeType).toBe('image/webp');
  });

  it('WebP 不支持：回退 JPEG Q90 并先铺白底', async () => {
    const ctxs = captureCtxs();
    const toBlobCalls = mockToBlob({ probeType: 'image/png' }); // 探测返回非 WebP → 不支持
    const bitmap = fakeBitmap(1000, 500);
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(bitmap));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(makePhotoFile());

    expect(toBlobCalls[1]).toEqual({ type: 'image/jpeg', quality: 0.9 });
    expect(ctxs[0].fillStyle).toBe('#ffffff');
    expect(ctxs[0].fillRect).toHaveBeenCalledWith(0, 0, 1000, 500);
    expect(result.mimeType).toBe('image/jpeg');
    expect(result.file.name).toBe('photo.jpg');
  });

  it('createImageBitmap 失败 → HTMLImageElement 回退，不二次施加 EXIF 旋转矩阵', async () => {
    const ctxs = captureCtxs();
    mockToBlob();
    vi.stubGlobal('createImageBitmap', vi.fn().mockRejectedValue(new Error('无 bitmap 支持')));
    vi.stubGlobal('Image', fakeImageClass(1500, 3000));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(buildJpeg({ orientation: 6 }));

    // 现代浏览器 HTMLImageElement 已自动按 EXIF 旋正为 1500×3000 → 缩放至 1280×2560，不再调用 transform
    const ctx = ctxs[0];
    expect(ctx.transform).not.toHaveBeenCalled();
    expect(ctx.drawImage).toHaveBeenCalledWith(expect.anything(), 0, 0, 1280, 2560);
    expect(result.resized).toBe(true);
    expect(result.width).toBe(1280);
    expect(result.height).toBe(2560);
  });

  it('方向 2 JPEG 在 HTMLImageElement 回退时不二次镜像', async () => {
    const ctxs = captureCtxs();
    mockToBlob();
    vi.stubGlobal('createImageBitmap', vi.fn().mockRejectedValue(new Error('x')));
    vi.stubGlobal('Image', fakeImageClass(3000, 1500));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(buildJpeg({ orientation: 2 }));

    expect(ctxs[0].transform).not.toHaveBeenCalled();
    expect(ctxs[0].drawImage).toHaveBeenCalledWith(expect.anything(), 0, 0, 2560, 1280);
    expect(result.width).toBe(2560);
    expect(result.height).toBe(1280);
  });

  it('crypto.subtle 缺失：sha256 回退为「字节数-时间戳」', async () => {
    captureCtxs();
    mockToBlob();
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(fakeBitmap(100, 100)));
    vi.stubGlobal('crypto', {}); // 无 subtle → 回退路径

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(makePhotoFile());

    expect(result.sha256).toMatch(/^512-\d+$/); // 编码 blob 为 512 字节
  });

  it('正式编码 toBlob 返回 null → 抛「浏览器图片编码失败」', async () => {
    captureCtxs();
    mockToBlob({ mainNull: true });
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(fakeBitmap(100, 100)));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    await expect(slim(makePhotoFile())).rejects.toThrow('浏览器图片编码失败');
  });

  it('自定义 maxLongEdge：2000×1000 在 1280 上限下等比缩放', async () => {
    const ctxs = captureCtxs();
    mockToBlob();
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue(fakeBitmap(2000, 1000)));

    const { slimImageBeforeUpload: slim } = await freshSlimmer();
    const result = await slim(makePhotoFile(), 1280);

    expect(result.resized).toBe(true);
    expect(result.width).toBe(1280);
    expect(result.height).toBe(640);
    expect(ctxs[0].drawImage).toHaveBeenCalledWith(expect.anything(), 0, 0, 1280, 640);
  });
});
