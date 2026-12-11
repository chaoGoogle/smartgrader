import { deflateSync } from 'node:zlib';
import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter } from './helpers';

/**
 * 生成指定尺寸的噪声 RGBA PNG 缓冲区（纯 Node zlib，无外部依赖）。
 * 高频像素噪声使 canvas WebP 压缩后仍保持 ~300–500KB，配合 CDP 上行限速可稳定观测真实 XHR 上传进度。
 */
function makeNoisyPngBuffer(width: number, height: number): Buffer {
  const stride = 1 + width * 4;
  const raw = Buffer.allocUnsafe(stride * height);
  let seed = 0x12345678;
  for (let y = 0; y < height; y += 1) {
    const rowOff = y * stride;
    raw[rowOff] = 0; // filter type 0
    for (let x = 0; x < width; x += 1) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      const px = rowOff + 1 + x * 4;
      raw[px] = (seed >>> 24) & 0xff;
      raw[px + 1] = (seed >>> 16) & 0xff;
      raw[px + 2] = (seed >>> 8) & 0xff;
      raw[px + 3] = 255;
    }
  }
  const idat = deflateSync(raw, { level: 1 });

  const crcTable = new Uint32Array(256);
  for (let i = 0; i < 256; i += 1) {
    let c = i;
    for (let k = 0; k < 8; k += 1) {
      c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    crcTable[i] = c >>> 0;
  }
  const crc32 = (buf: Buffer): number => {
    let c = 0xffffffff;
    for (let i = 0; i < buf.length; i += 1) {
      c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
    }
    return (c ^ 0xffffffff) >>> 0;
  };
  const chunk = (type: string, data: Buffer): Buffer => {
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length, 0);
    const typeBuf = Buffer.from(type, 'ascii');
    const crcBuf = Buffer.alloc(4);
    crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
    return Buffer.concat([len, typeBuf, data, crcBuf]);
  };

  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // RGBA
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;

  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', ihdr),
    chunk('IDAT', idat),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

const NOISY_IMAGE_A = makeNoisyPngBuffer(680, 680);
const NOISY_IMAGE_B = makeNoisyPngBuffer(620, 620);

/** 读取题目编辑器中当前所有采分点（名称、说明、分值、核查方式）。 */
async function snapshotChecklist(page: import('@playwright/test').Page) {
  return page.evaluate(() => {
    const inputs = Array.from(document.querySelectorAll('input[placeholder="采分点名称"]'));
    return inputs.map((el) => {
      const row = el.closest('.grid');
      const nameInput = row?.querySelector('input[placeholder="采分点名称"]') as HTMLInputElement | null;
      const descInput = row?.querySelector('input[placeholder="判定说明"]') as HTMLInputElement | null;
      const ptsInput = row?.querySelector('input[aria-label="分值"]') as HTMLInputElement | null;
      const modeText = row?.querySelector('.ant-select-selection-item')?.textContent?.trim() ?? '';
      return {
        label: nameInput?.value ?? '',
        desc: descInput?.value ?? '',
        points: ptsInput?.value ?? '',
        mode: modeText,
      };
    });
  });
}

test('R1 验收: 参考图与学生作答实时上传进度可观测 + 增删换参考图不改动采分点（含未保存编辑）', async ({ page }) => {
  test.setTimeout(90_000);
  await page.goto('/');
  await registerAndEnter(page, 'r1prog');
  await createDemoAssignment(page);

  // 开启 CDP 上行限速，使真实 XHR upload.onprogress 稳定产生中间进度
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Network.enable');
  await cdp.send('Network.emulateNetworkConditions', {
    offline: false,
    latency: 20,
    downloadThroughput: 2 * 1024 * 1024,
    uploadThroughput: 85 * 1024, // 85 KB/s
  });

  try {
    // 1. 进入「题目与标准」测试参考图上传进度与采分点隔离
    await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();
    await expect(page.getByText(/采分核查清单 \(\d+\)/)).toBeVisible();

    // 在表单中做一次未保存的采分点编辑（修改第 1 项名称与分值，并新增一项自定义采分点），不点击「保存修改」
    const firstLabelInput = page.locator('input[placeholder="采分点名称"]').first();
    const originalFirstLabel = await firstLabelInput.inputValue();
    await firstLabelInput.fill(`${originalFirstLabel}_未保存编辑`);
    await page.getByRole('button', { name: /添加采分点/ }).click();
    const lastLabelInput = page.locator('input[placeholder="采分点名称"]').last();
    await lastLabelInput.fill('手动新增未保存采分点');
    const lastPointsInput = page.locator('input[aria-label="分值"]').last();
    await lastPointsInput.fill('2.5');

    const baselineChecklist = await snapshotChecklist(page);
    expect(baselineChecklist.length).toBeGreaterThan(1);

    // 挂载 DOM 观察器以捕获所有实时参考图上传进度文本
    await page.evaluate(() => {
      (window as unknown as { __refProgressSamples: string[] }).__refProgressSamples = [];
      const observer = new MutationObserver(() => {
        const text = document.body.innerText;
        const m = text.match(/正在上传标准参考图（(\d+)%）/);
        if (m) {
          (window as unknown as { __refProgressSamples: string[] }).__refProgressSamples.push(m[1]);
        }
      });
      observer.observe(document.body, { childList: true, subtree: true, characterData: true });
      (window as unknown as { __refObserver: MutationObserver }).__refObserver = observer;
    });

    // 上传参考图 A
    const refInput = page.locator('input[type="file"][accept="image/*"]').first();
    await refInput.setInputFiles({
      name: 'ref-a.png',
      mimeType: 'image/png',
      buffer: NOISY_IMAGE_A,
    });

    await expect(page.locator('img[alt="本题标准参考图"]')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole('button', { name: /替换参考图/ })).toBeVisible();

    const refSamples = await page.evaluate(() => {
      const w = window as unknown as { __refProgressSamples: string[]; __refObserver?: MutationObserver };
      w.__refObserver?.disconnect();
      return w.__refProgressSamples.map((s) => Number(s));
    });
    const refIntermediate = refSamples.filter((n) => n > 0 && n < 100);
    expect(refIntermediate.length).toBeGreaterThan(0);

    // 校验上传参考图后：采分点条目数与未保存编辑内容 100% 保持一致
    expect(await snapshotChecklist(page)).toEqual(baselineChecklist);

    // 替换参考图 B -> 采分点条目数与内容依然 100% 一致
    await refInput.setInputFiles({
      name: 'ref-b.png',
      mimeType: 'image/png',
      buffer: NOISY_IMAGE_B,
    });
    await expect(page.getByText(/正在上传标准参考图/)).toBeVisible({ timeout: 10_000 });
    await expect(page.getByText(/正在上传标准参考图/)).toBeHidden({ timeout: 30_000 });
    await expect(page.getByRole('button', { name: /替换参考图/ })).toBeEnabled();
    expect(await snapshotChecklist(page)).toEqual(baselineChecklist);

    // 删除参考图 -> 采分点条目数与内容依然 100% 一致
    await page.getByRole('button', { name: /删除标准图/ }).click();
    await page.getByRole('tooltip').getByRole('button', { name: /删\s*除/ }).click();
    await expect(page.locator('img[alt="本题标准参考图"]')).toBeHidden({ timeout: 15_000 });
    expect(await snapshotChecklist(page)).toEqual(baselineChecklist);

    // 2. 进入「收图与初评」验证学生作答双文件上传的实时整数进度（无 0.42 浮点计数）
    await page.locator('aside').getByRole('button', { name: /收图与初评/ }).click();
    await page.getByLabel('学号').fill('202688');
    await page.getByLabel('姓名').fill('测试进度');

    await page.evaluate(() => {
      (window as unknown as { __stuProgressTexts: string[] }).__stuProgressTexts = [];
      const observer = new MutationObserver(() => {
        const matches = document.body.innerText.match(/正在上传第\s*[^\s/]+\s*\/\s*\d+\s*张（\d+%）/g);
        if (matches) {
          (window as unknown as { __stuProgressTexts: string[] }).__stuProgressTexts.push(...matches);
        }
      });
      observer.observe(document.body, { childList: true, subtree: true, characterData: true });
      (window as unknown as { __stuObserver: MutationObserver }).__stuObserver = observer;
    });

    const studentInput = page.locator('input[type="file"][multiple]').first();
    await studentInput.setInputFiles([
      { name: 'stu-p1.png', mimeType: 'image/png', buffer: NOISY_IMAGE_A },
      { name: 'stu-p2.png', mimeType: 'image/png', buffer: NOISY_IMAGE_B },
    ]);

    await expect(page.getByText('本次上传记录')).toBeVisible({ timeout: 45_000 });
    await expect(page.getByRole('cell', { name: '测试进度' })).toBeVisible({ timeout: 45_000 });

    const stuSamples = await page.evaluate(() => {
      const w = window as unknown as { __stuProgressTexts: string[]; __stuObserver?: MutationObserver };
      w.__stuObserver?.disconnect();
      return w.__stuProgressTexts;
    });
    expect(stuSamples.length).toBeGreaterThan(0);

    let sawIntermediatePercent = false;
    for (const line of stuSamples) {
      const m = line.match(/正在上传第\s*([^\s/]+)\s*\/\s*(\d+)\s*张（(\d+)%）/);
      expect(m).not.toBeNull();
      // 严禁出现浮点数（如 0.42）
      expect(m![1]).toMatch(/^\d+$/);
      const cur = Number(m![1]);
      const total = Number(m![2]);
      const pct = Number(m![3]);
      expect(cur).toBeGreaterThanOrEqual(1);
      expect(cur).toBeLessThanOrEqual(total);
      if (pct > 0 && pct < 100) {
        sawIntermediatePercent = true;
      }
    }
    expect(sawIntermediatePercent).toBeTruthy();
  } finally {
    await cdp.send('Network.emulateNetworkConditions', {
      offline: false,
      latency: 0,
      downloadThroughput: -1,
      uploadThroughput: -1,
    }).catch(() => undefined);
    await cdp.detach().catch(() => undefined);
  }
});
