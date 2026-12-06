/**
 * usePrefetchNext 单元测试（Prefetch N+2 静默预取）。
 * 用 renderHook 驱动 currentIndex 变化，配合假定时器触发 100ms 空闲帧回调；
 * 以 TrackingImage 桩记录 new Image() 的 src 创建序列，验证：
 * 首/末题越界不预取、已预取 URL 去重、Set 上限 200 的 FIFO 淘汰与淘汰后重取、
 * decode 失败回滚、cleanup 清理定时器、clearPrefetchCache 清空记录。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from '@testing-library/react';
import { clearPrefetchCache, usePrefetchNext } from './usePrefetchNext';

interface CreatedImage {
  src: string;
  decoding: string;
}

/** 构造记录型 Image 桩：src 赋值即入列，decode 可配置成功/失败。 */
function makeImageTracker(opts: { decodeFails?: boolean } = {}) {
  const created: CreatedImage[] = [];
  class TrackingImage {
    decoding = 'sync';
    private _src = '';
    get src(): string {
      return this._src;
    }
    set src(value: string) {
      this._src = value;
      created.push({ src: value, decoding: this.decoding });
    }
    decode(): Promise<void> {
      return opts.decodeFails ? Promise.reject(new Error('decode 失败')) : Promise.resolve();
    }
  }
  return { created, TrackingImage };
}

/** 统计某 URL 被 new Image() 创建的次数。 */
function countSrc(created: CreatedImage[], src: string): number {
  return created.filter((c) => c.src === src).length;
}

describe('usePrefetchNext', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    clearPrefetchCache(); // 模块级 Set 跨用例共享，逐一清空
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('首题：预取后 2 张 preview（N+1/N+2），跳过当前', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    renderHook(({ urls, idx }) => usePrefetchNext(urls, idx, 2), {
      initialProps: { urls: ['a.webp', 'b.webp', 'c.webp', 'd.webp'], idx: 0 },
    });
    await vi.advanceTimersByTimeAsync(100);

    expect(created.map((c) => c.src)).toEqual(['b.webp', 'c.webp']);
    expect(created.every((c) => c.decoding === 'async')).toBe(true);
  });

  it('末题越界：currentIndex 为末题时无预取；倒数第二题只预取 1 张', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const urls = ['a.webp', 'b.webp', 'c.webp'];
    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: urls, idx: 2 },
    });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(0); // 末题：后 2 个下标越界

    rerender({ u: [...urls], idx: 1 }); // 新数组身份强制 effect 重跑
    await vi.advanceTimersByTimeAsync(100);
    expect(created.map((c) => c.src)).toEqual(['c.webp']); // 仅 N+1 存在
  });

  it('currentIndex 为负 / 空队列：不预取', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: ['a.webp', 'b.webp'], idx: -1 },
    });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(0);

    rerender({ u: [] as string[], idx: 0 });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(0);
  });

  it('同一索引重复渲染（新数组身份）：已预取 URL 不重复创建 Image', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const urls = ['a.webp', 'b.webp', 'c.webp', 'd.webp'];
    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: urls, idx: 0 },
    });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(2);

    rerender({ u: [...urls], idx: 0 }); // b/c 已在 Set → targets 为空
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(2);
  });

  it('decode 失败回滚：URL 移出 Set，同索引重渲染可再次预取', async () => {
    const { created, TrackingImage } = makeImageTracker({ decodeFails: true });
    vi.stubGlobal('Image', TrackingImage);

    const urls = ['a.webp', 'b.webp', 'c.webp', 'd.webp'];
    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: urls, idx: 0 },
    });
    await vi.advanceTimersByTimeAsync(100); // run 执行，b/c 入 Set 后 decode 拒绝
    expect(created).toHaveLength(2);

    rerender({ u: [...urls], idx: 0 }); // catch 已回滚 → b/c 重新入 targets
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(4);
    expect(countSrc(created, 'b.webp')).toBe(2);
    expect(countSrc(created, 'c.webp')).toBe(2);
  });

  it('Set 上限 200：FIFO 淘汰最旧 URL，被淘汰后可重新预取', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const urls = Array.from({ length: 205 }, (_, i) => `u${i}.webp`);
    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: urls, idx: 0 },
    });
    await vi.advanceTimersByTimeAsync(100); // 入 Set：u1、u2

    // 逐步推进 currentIndex：每步新增 1 个 URL，Set 填满 200 后开始淘汰最旧
    for (let k = 1; k <= 201; k += 1) {
      rerender({ u: [...urls], idx: k });
      await vi.advanceTimersByTimeAsync(100);
    }
    // 此时 u1（最早入 Set）已被 FIFO 淘汰；回到 idx 0 应重新预取 u1/u2
    rerender({ u: [...urls], idx: 0 });
    await vi.advanceTimersByTimeAsync(100);

    expect(countSrc(created, 'u1.webp')).toBe(2);
    expect(countSrc(created, 'u2.webp')).toBe(2);
  });

  it('cleanup：卸载前 100ms 定时器未触发 → 不预取', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const { unmount } = renderHook(() =>
      usePrefetchNext(['a.webp', 'b.webp', 'c.webp'], 0, 2),
    );
    unmount(); // cleanup 清除 setTimeout
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(0);
  });

  it('clearPrefetchCache：清空记录后同索引重新预取', async () => {
    const { created, TrackingImage } = makeImageTracker();
    vi.stubGlobal('Image', TrackingImage);

    const urls = ['a.webp', 'b.webp', 'c.webp', 'd.webp'];
    const { rerender } = renderHook(({ u, idx }) => usePrefetchNext(u, idx, 2), {
      initialProps: { u: urls, idx: 0 },
    });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(2);

    clearPrefetchCache();
    rerender({ u: [...urls], idx: 0 });
    await vi.advanceTimersByTimeAsync(100);
    expect(created).toHaveLength(4);
    expect(countSrc(created, 'b.webp')).toBe(2);
  });
});
